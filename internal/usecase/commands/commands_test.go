package commands_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/commands"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/webhooks"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/stretchr/testify/require"
)

// memCommands is an in-memory CustomCommandsRepo.
type memCommands struct {
	mu    sync.Mutex
	cmds  map[int64]entity.CustomCommand
	next  int64
	lists int // how many times List was read
}

func newMemCommands() *memCommands { return &memCommands{cmds: map[int64]entity.CustomCommand{}} }

func (m *memCommands) List(context.Context) ([]entity.CustomCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.lists++

	out := make([]entity.CustomCommand, 0, len(m.cmds))
	for id := range m.cmds {
		out = append(out, m.cmds[id])
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })

	return out, nil
}

func (m *memCommands) Get(_ context.Context, id int64) (entity.CustomCommand, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.cmds[id]

	return c, ok, nil
}

func (m *memCommands) Create(_ context.Context, c *entity.CustomCommand) (entity.CustomCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for id := range m.cmds {
		if m.cmds[id].Name == c.Name {
			return entity.CustomCommand{}, entity.ErrInvalidCustomCommand
		}
	}

	m.next++
	c.ID = m.next
	m.cmds[c.ID] = *c

	return *c, nil
}

func (m *memCommands) Update(_ context.Context, c *entity.CustomCommand) (entity.CustomCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.cmds[c.ID] = *c

	return *c, nil
}

func (m *memCommands) Delete(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, ok := m.cmds[id]
	delete(m.cmds, id)

	return ok, nil
}

func (m *memCommands) SaveCall(_ context.Context, id int64, status int, errText string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	c := m.cmds[id]
	c.LastStatus, c.LastError, c.LastCalledAt = status, errText, &at
	m.cmds[id] = c

	return nil
}

func ptr[T any](v T) *T { return &v }

// get reads a command back from r.
func get(t *testing.T, r *memCommands, id int64) entity.CustomCommand {
	t.Helper()

	c, found, err := r.Get(context.Background(), id)
	require.NoError(t, err)
	require.True(t, found)

	return c
}

// write answers a test request, failing the test if it cannot.
func write(t *testing.T, w io.Writer, body string) {
	t.Helper()

	if _, err := w.Write([]byte(body)); err != nil {
		t.Error(err)
	}
}

// decode reads a call the bot posted.
func decode(t *testing.T, req *http.Request, call *entity.CommandCall) {
	t.Helper()

	if err := json.NewDecoder(req.Body).Decode(call); err != nil {
		t.Error(err)
	}
}

func newUseCase(r *memCommands, opts ...commands.Option) *commands.UseCase {
	return commands.New(r, []string{"album", "ping"}, logger.New("error"), opts...)
}

func weatherInput(url string) entity.CustomCommandInput {
	return entity.CustomCommandInput{
		Name: ptr(" Weather "), Description: ptr("Ask the sky"), URL: ptr(url), Input: ptr("Which city"),
	}
}

func TestCreateValidates(t *testing.T) {
	t.Parallel()

	uc := newUseCase(newMemCommands())
	ctx := context.Background()

	cmd, secret, err := uc.Create(ctx, weatherInput("https://example.com/weather"))
	require.NoError(t, err)
	require.Equal(t, "weather", cmd.Name, "the name is trimmed and lower-cased")
	require.True(t, cmd.Enabled)
	require.True(t, strings.HasPrefix(secret, "whsec_"))

	for name, in := range map[string]entity.CustomCommandInput{
		"a built-in name":    {Name: ptr("album"), Description: ptr("x"), URL: ptr("https://example.com")},
		"a taken name":       weatherInput("https://example.com/other"),
		"a bad name":         {Name: ptr("two words"), Description: ptr("x"), URL: ptr("https://example.com")},
		"no description":     {Name: ptr("roll"), URL: ptr("https://example.com")},
		"a relative url":     {Name: ptr("roll"), Description: ptr("x"), URL: ptr("/roll")},
		"a long description": {Name: ptr("roll"), Description: ptr(strings.Repeat("字", 101)), URL: ptr("https://example.com")},
	} {
		_, _, err = uc.Create(ctx, in)
		require.ErrorIs(t, err, entity.ErrInvalidCustomCommand, name)
	}
}

func TestInputRequiredNeedsAnInput(t *testing.T) {
	t.Parallel()

	uc := newUseCase(newMemCommands())

	cmd, _, err := uc.Create(context.Background(), entity.CustomCommandInput{
		Name: ptr("roll"), Description: ptr("Roll a die"), URL: ptr("https://example.com"), InputRequired: ptr(true),
	})
	require.NoError(t, err)
	require.False(t, cmd.InputRequired, "a command without an input cannot require one")
}

func TestFindCachesUntilAnEdit(t *testing.T) {
	t.Parallel()

	r := newMemCommands()
	uc := newUseCase(r)
	ctx := context.Background()

	changed := make(chan struct{}, 4)
	uc.SetOnChange(func() { changed <- struct{}{} })

	cmd, _, err := uc.Create(ctx, weatherInput("https://example.com/weather"))
	require.NoError(t, err)
	<-changed

	_, found, err := uc.Find(ctx, "weather")
	require.NoError(t, err)
	require.True(t, found)

	reads := r.lists
	_, found, err = uc.Find(ctx, "nope")
	require.NoError(t, err)
	require.False(t, found)

	_, err = uc.Enabled(ctx)
	require.NoError(t, err)
	require.Equal(t, reads, r.lists, "the second lookup is served from the cache")

	_, _, found, err = uc.Update(ctx, cmd.ID, entity.CustomCommandInput{Enabled: ptr(false)}, false)
	require.NoError(t, err)
	require.True(t, found)
	<-changed

	_, found, err = uc.Find(ctx, "weather")
	require.NoError(t, err)
	require.False(t, found, "a disabled command is not found")

	enabled, err := uc.Enabled(ctx)
	require.NoError(t, err)
	require.Empty(t, enabled)
}

func TestInvokeSignsAndReads(t *testing.T) {
	t.Parallel()

	var (
		gotBody []byte
		gotSig  string
		gotName string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var err error
		if gotBody, err = io.ReadAll(req.Body); err != nil {
			t.Error(err)
		}

		gotSig = req.Header.Get("X-Sendmemes-Signature")
		gotName = req.Header.Get("X-Sendmemes-Command")

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		write(t, w, `{"content": "  Sunny in Taipei  "}`)
	}))
	t.Cleanup(srv.Close)

	r := newMemCommands()
	now := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)
	uc := newUseCase(r, commands.WithClient(srv.Client()), commands.WithClock(func() time.Time { return now }))
	ctx := context.Background()

	cmd, secret, err := uc.Create(ctx, weatherInput(srv.URL))
	require.NoError(t, err)

	saved := get(t, r, cmd.ID)

	reply, err := uc.Invoke(ctx, &saved, &entity.CommandCall{
		Input: "Taipei", User: entity.CommandUser{ID: "u1", Name: "aaron"}, ChannelID: "c1", Via: entity.CommandViaSlash,
	})
	require.NoError(t, err)
	require.Equal(t, entity.CommandReply{Status: http.StatusOK, Content: "Sunny in Taipei"}, reply)

	require.Equal(t, "weather", gotName)
	require.Equal(t, webhooks.Sign(secret, now.Unix(), gotBody), gotSig)

	var call entity.CommandCall
	require.NoError(t, json.Unmarshal(gotBody, &call))
	require.Equal(t, "weather", call.Command)
	require.Equal(t, "Taipei", call.Input)
	require.Equal(t, "aaron", call.User.Name)
	require.True(t, call.SentAt.Equal(now))

	after := get(t, r, cmd.ID)
	require.Equal(t, http.StatusOK, after.LastStatus)
	require.Empty(t, after.LastError)
	require.NotNil(t, after.LastCalledAt)
}

func TestInvokeAnswers(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("a", entity.MaxCommandReplyLen+10)

	cases := []struct {
		name        string
		status      int
		contentType string
		body        string
		want        string
		wantErr     bool
	}{
		{name: "plain text", status: 200, contentType: "text/plain", body: "pong\n", want: "pong"},
		{name: "no content", status: 204, want: ""},
		{name: "empty object", status: 200, contentType: "application/json", body: "{}", want: ""},
		{name: "cut to fit", status: 200, contentType: "text/plain", body: long, want: long[:entity.MaxCommandReplyLen-1] + "…"},
		{name: "bad json", status: 200, contentType: "application/json", body: "[1,2]", wantErr: true},
		{name: "rejected", status: 500, contentType: "text/plain", body: "boom", wantErr: true},
		{name: "too large", status: 200, contentType: "text/plain", body: strings.Repeat("x", 65<<10), wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}

				w.WriteHeader(tc.status)
				write(t, w, tc.body)
			}))
			t.Cleanup(srv.Close)

			r := newMemCommands()
			uc := newUseCase(r, commands.WithClient(srv.Client()))
			ctx := context.Background()

			cmd, _, err := uc.Create(ctx, weatherInput(srv.URL))
			require.NoError(t, err)

			reply, err := uc.Invoke(ctx, &cmd, &entity.CommandCall{Via: entity.CommandViaPrefix})
			require.Equal(t, tc.status, reply.Status)

			after := get(t, r, cmd.ID)
			if tc.wantErr {
				require.Error(t, err)
				require.NotEmpty(t, after.LastError)

				return
			}

			require.NoError(t, err)
			require.Equal(t, tc.want, reply.Content)
			require.Empty(t, after.LastError)
		})
	}
}

func TestInvokeDropsInputTheCommandDoesNotTake(t *testing.T) {
	t.Parallel()

	var call entity.CommandCall

	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		decode(t, req, &call)
	}))
	t.Cleanup(srv.Close)

	uc := newUseCase(newMemCommands(), commands.WithClient(srv.Client()))
	ctx := context.Background()

	cmd, _, err := uc.Create(ctx, entity.CustomCommandInput{Name: ptr("roll"), Description: ptr("Roll"), URL: ptr(srv.URL)})
	require.NoError(t, err)

	_, err = uc.Invoke(ctx, &cmd, &entity.CommandCall{Input: "stray words", Via: entity.CommandViaPrefix})
	require.NoError(t, err)
	require.Empty(t, call.Input)
}

func TestTestCallsAsTheDashboard(t *testing.T) {
	t.Parallel()

	var call entity.CommandCall

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		decode(t, req, &call)
		write(t, w, "ok")
	}))
	t.Cleanup(srv.Close)

	uc := newUseCase(newMemCommands(), commands.WithClient(srv.Client()))
	ctx := context.Background()

	cmd, _, err := uc.Create(ctx, weatherInput(srv.URL))
	require.NoError(t, err)

	reply, found, err := uc.Test(ctx, cmd.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "ok", reply.Content)
	require.Equal(t, entity.CommandViaTest, call.Via)
	require.Equal(t, "dashboard", call.User.Name)

	_, found, err = uc.Test(ctx, 999)
	require.NoError(t, err)
	require.False(t, found)
}

func TestCreateStopsAtTheLimit(t *testing.T) {
	t.Parallel()

	r := newMemCommands()
	for i := range entity.MaxCustomCommands {
		r.cmds[int64(i+1)] = entity.CustomCommand{ID: int64(i + 1), Name: "c" + string(rune('a'+i%26)) + string(rune('a'+i/26))}
	}

	r.next = entity.MaxCustomCommands

	_, _, err := newUseCase(r).Create(context.Background(), weatherInput("https://example.com"))
	require.True(t, errors.Is(err, entity.ErrInvalidCustomCommand), "got %v", err)
}
