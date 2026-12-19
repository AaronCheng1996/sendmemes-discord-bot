// Package commands runs the Discord commands added from the dashboard. Each
// call is posted, signed like a webhook delivery, to the command's URL, and
// what the service answers is what the bot posts back.
package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/webhooks"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
)

const (
	// callTimeout bounds one call. A slash command has 15 minutes to answer
	// once deferred, but a person is waiting on it.
	callTimeout = 10 * time.Second
	// maxReplyBytes bounds what is read of an answer: well above the 2000
	// characters Discord shows, below anything that hurts.
	maxReplyBytes = 64 << 10
	// maxErrorLen bounds the error kept for the dashboard.
	maxErrorLen = 300
	// userAgent names the bot to the service.
	userAgent = "sendmemes-command/1"
)

var (
	// errRejected means the service answered, but not with a 2xx.
	errRejected = errors.New("the service rejected the call")
	// errBadReply means the answer could not be read as one.
	errBadReply = errors.New("the service's answer could not be read")
)

// UseCase manages the custom commands and runs them.
type UseCase struct {
	repo     repo.CustomCommandsRepo
	reserved map[string]bool
	client   *http.Client
	l        logger.Interface
	now      func() time.Time

	// mu guards enabled, the enabled commands by name (nil until first
	// read, and again after every edit), and onChange.
	mu       sync.Mutex
	enabled  map[string]entity.CustomCommand
	onChange func()
}

// Option configures a UseCase.
type Option func(*UseCase)

// WithClient replaces the HTTP client, for tests.
func WithClient(c *http.Client) Option { return func(uc *UseCase) { uc.client = c } }

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) Option { return func(uc *UseCase) { uc.now = now } }

// New creates the use case. reserved are the bot's own command names, which a
// custom command may not take.
func New(r repo.CustomCommandsRepo, reserved []string, l logger.Interface, opts ...Option) *UseCase {
	uc := &UseCase{
		repo: r, reserved: make(map[string]bool, len(reserved)), l: l, now: time.Now,
		client: &http.Client{Timeout: callTimeout},
	}
	for _, name := range reserved {
		uc.reserved[name] = true
	}

	for _, opt := range opts {
		opt(uc)
	}

	return uc
}

// SetOnChange sets what runs after every edit: the bot re-registers its
// commands with Discord there. It runs on its own goroutine.
func (uc *UseCase) SetOnChange(fn func()) {
	uc.mu.Lock()
	defer uc.mu.Unlock()

	uc.onChange = fn
}

// changed drops the cache and tells whoever registered for edits.
func (uc *UseCase) changed() {
	uc.mu.Lock()
	uc.enabled = nil
	fn := uc.onChange
	uc.mu.Unlock()

	if fn != nil {
		go fn()
	}
}

// List returns every command, by name.
func (uc *UseCase) List(ctx context.Context) ([]entity.CustomCommand, error) {
	cmds, err := uc.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("CustomCommandsUseCase - List: %w", err)
	}

	return cmds, nil
}

// apply lays in over cmd, refusing a name the bot already uses.
func (uc *UseCase) apply(in *entity.CustomCommandInput, cmd *entity.CustomCommand) error {
	if err := in.Apply(cmd); err != nil {
		return err
	}

	if uc.reserved[cmd.Name] {
		return fmt.Errorf("%w: /%s is one of the bot's own commands", entity.ErrInvalidCustomCommand, cmd.Name)
	}

	return nil
}

// Create makes a command and returns its signing secret, shown this once.
func (uc *UseCase) Create(ctx context.Context, in entity.CustomCommandInput) (entity.CustomCommand, string, error) {
	cmd := entity.CustomCommand{Enabled: true}
	if err := uc.apply(&in, &cmd); err != nil {
		return entity.CustomCommand{}, "", err
	}

	existing, err := uc.repo.List(ctx)
	if err != nil {
		return entity.CustomCommand{}, "", fmt.Errorf("CustomCommandsUseCase - Create: %w", err)
	}

	if len(existing) >= entity.MaxCustomCommands {
		return entity.CustomCommand{}, "", fmt.Errorf("%w: at most %d commands can be added",
			entity.ErrInvalidCustomCommand, entity.MaxCustomCommands)
	}

	if cmd.Secret, err = entity.NewWebhookSecret(); err != nil {
		return entity.CustomCommand{}, "", err
	}

	saved, err := uc.repo.Create(ctx, &cmd)
	if err != nil {
		return entity.CustomCommand{}, "", fmt.Errorf("CustomCommandsUseCase - Create: %w", err)
	}

	uc.changed()

	return saved, cmd.Secret, nil
}

// Update changes a command; with rotateSecret it also gets a new secret,
// returned the once.
func (uc *UseCase) Update(
	ctx context.Context, id int64, in entity.CustomCommandInput, rotateSecret bool,
) (saved entity.CustomCommand, secret string, found bool, err error) {
	cmd, found, err := uc.repo.Get(ctx, id)
	if err != nil || !found {
		return entity.CustomCommand{}, "", found, err
	}

	if aerr := uc.apply(&in, &cmd); aerr != nil {
		return entity.CustomCommand{}, "", true, aerr
	}

	if rotateSecret {
		if secret, err = entity.NewWebhookSecret(); err != nil {
			return entity.CustomCommand{}, "", true, err
		}

		cmd.Secret = secret
	}

	if saved, err = uc.repo.Update(ctx, &cmd); err != nil {
		return entity.CustomCommand{}, "", true, fmt.Errorf("CustomCommandsUseCase - Update: %w", err)
	}

	uc.changed()

	return saved, secret, true, nil
}

// Delete removes a command.
func (uc *UseCase) Delete(ctx context.Context, id int64) (bool, error) {
	found, err := uc.repo.Delete(ctx, id)
	if err != nil {
		return false, fmt.Errorf("CustomCommandsUseCase - Delete: %w", err)
	}

	if found {
		uc.changed()
	}

	return found, nil
}

// Test calls a command now, as the dashboard, enabled or not.
func (uc *UseCase) Test(ctx context.Context, id int64) (reply entity.CommandReply, found bool, err error) {
	cmd, found, err := uc.repo.Get(ctx, id)
	if err != nil || !found {
		return entity.CommandReply{}, found, err
	}

	reply, err = uc.Invoke(ctx, &cmd, &entity.CommandCall{
		User: entity.CommandUser{Name: "dashboard"},
		Via:  entity.CommandViaTest,
	})

	return reply, true, err
}

// load returns the enabled commands by name, reading them on the first call
// after an edit.
func (uc *UseCase) load(ctx context.Context) (map[string]entity.CustomCommand, error) {
	uc.mu.Lock()
	cached := uc.enabled
	uc.mu.Unlock()

	if cached != nil {
		return cached, nil
	}

	cmds, err := uc.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("CustomCommandsUseCase - load: %w", err)
	}

	byName := make(map[string]entity.CustomCommand, len(cmds))

	for i := range cmds {
		if cmds[i].Enabled {
			byName[cmds[i].Name] = cmds[i]
		}
	}

	uc.mu.Lock()
	uc.enabled = byName
	uc.mu.Unlock()

	return byName, nil
}

// Enabled returns the commands the bot registers, by name.
func (uc *UseCase) Enabled(ctx context.Context) ([]entity.CustomCommand, error) {
	byName, err := uc.load(ctx)
	if err != nil {
		return nil, err
	}

	out := slices.Collect(maps.Values(byName))
	slices.SortFunc(out, func(a, b entity.CustomCommand) int { return strings.Compare(a.Name, b.Name) })

	return out, nil
}

// Find returns the enabled command called name. It reads a cache, since every
// ! message another bot answers asks it too.
func (uc *UseCase) Find(ctx context.Context, name string) (entity.CustomCommand, bool, error) {
	byName, err := uc.load(ctx)
	if err != nil {
		return entity.CustomCommand{}, false, err
	}

	cmd, ok := byName[name]

	return cmd, ok, nil
}

// Invoke posts call to cmd's URL and returns what to post back. The reply's
// Status is set whenever the service answered, even with an error. How the
// call went is recorded for the dashboard either way.
func (uc *UseCase) Invoke(ctx context.Context, cmd *entity.CustomCommand, call *entity.CommandCall) (entity.CommandReply, error) {
	call.Command = cmd.Name
	call.SentAt = uc.now().UTC()

	if cmd.Input == "" {
		call.Input = ""
	}

	reply, err := uc.post(ctx, cmd, call)

	errText := ""
	if err != nil {
		errText = truncate(err.Error(), maxErrorLen)
	}

	// Record even when the caller has gone: the dashboard wants to see it.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
	defer cancel()

	if serr := uc.repo.SaveCall(saveCtx, cmd.ID, reply.Status, errText, call.SentAt); serr != nil {
		uc.l.Warn("custom commands: recording a call to /%s: %v", cmd.Name, serr)
	}

	return reply, err
}

// post sends one call and reads the answer.
func (uc *UseCase) post(ctx context.Context, cmd *entity.CustomCommand, call *entity.CommandCall) (entity.CommandReply, error) {
	body, err := json.Marshal(call)
	if err != nil {
		return entity.CommandReply{}, fmt.Errorf("encoding the call: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cmd.URL, bytes.NewReader(body))
	if err != nil {
		return entity.CommandReply{}, fmt.Errorf("building the request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/plain")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("X-Sendmemes-Command", cmd.Name)
	req.Header.Set("X-Sendmemes-Signature", webhooks.Sign(cmd.Secret, call.SentAt.Unix(), body))

	resp, err := uc.client.Do(req)
	if err != nil {
		return entity.CommandReply{}, fmt.Errorf("calling the service: %w", err)
	}
	defer resp.Body.Close()

	reply := entity.CommandReply{Status: resp.StatusCode}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return reply, fmt.Errorf("%w: HTTP %d", errRejected, resp.StatusCode)
	}

	reply.Content, err = readReply(resp)

	return reply, err
}

// readReply reads an answer: JSON {"content": "..."}, or any other type as the
// text itself. It comes back trimmed, valid UTF-8, and cut to fit a message.
func readReply(resp *http.Response) (string, error) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes+1))
	if err != nil {
		return "", fmt.Errorf("reading the answer: %w", err)
	}

	if len(body) > maxReplyBytes {
		return "", fmt.Errorf("%w: it is over %d KiB", errBadReply, maxReplyBytes>>10)
	}

	text := string(body)

	mediaType, _, perr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if perr == nil && mediaType == "application/json" && len(bytes.TrimSpace(body)) > 0 {
		var answer struct {
			Content string `json:"content"`
		}

		if err = json.Unmarshal(body, &answer); err != nil {
			return "", fmt.Errorf(`%w: JSON must be an object like {"content": "..."}`, errBadReply)
		}

		text = answer.Content
	}

	return entity.TruncateReply(strings.TrimSpace(strings.ToValidUTF8(text, "\uFFFD"))), nil
}

// truncate cuts s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return strings.ToValidUTF8(s[:n], "")
}
