package entity

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// CustomCommand is a Discord command added from the dashboard. The bot
// registers it next to its own commands, forwards every call to URL, and
// posts what the service answers.
type CustomCommand struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	URL         string `json:"url"`
	// Secret signs every call, the way a webhook delivery is signed. It is
	// sent back only when it is made.
	Secret string `json:"-"`
	// Input, when set, describes the one text argument the command takes:
	// the slash form offers it as an option, the ! form reads the rest of
	// the line. Empty means the command takes none.
	Input         string `json:"input"`
	InputRequired bool   `json:"input_required"`
	// Manage limits the command to members with Manage Channels.
	Manage  bool `json:"manage"`
	Enabled bool `json:"enabled"`
	// LastStatus, LastError and LastCalledAt describe the most recent call.
	LastStatus   int        `json:"last_status,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	LastCalledAt *time.Time `json:"last_called_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// ErrInvalidCustomCommand is returned for a command that cannot be saved as
// asked.
var ErrInvalidCustomCommand = errors.New("invalid custom command")

const (
	// MaxCustomCommands bounds how many commands the dashboard may add.
	// Discord takes 100 per application; the bot's own need some of them.
	MaxCustomCommands = 50
	// maxCommandDescriptionLen is Discord's limit on a description.
	maxCommandDescriptionLen = 100
	// MaxCommandReplyLen is Discord's limit on a message's text.
	MaxCommandReplyLen = 2000
)

// commandNamePattern is a subset of what Discord takes for a command name.
var commandNamePattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// CustomCommandInput is what the dashboard sets on a command. On an update, a
// nil field keeps the command's own.
type CustomCommandInput struct {
	Name          *string
	Description   *string
	URL           *string
	Input         *string
	InputRequired *bool
	Manage        *bool
	Enabled       *bool
}

// Apply lays in over c, validating the result.
func (in *CustomCommandInput) Apply(c *CustomCommand) error {
	setTrimmed(&c.Name, in.Name)
	c.Name = strings.ToLower(c.Name)
	setTrimmed(&c.Description, in.Description)
	setTrimmed(&c.URL, in.URL)
	setTrimmed(&c.Input, in.Input)
	setBool(&c.InputRequired, in.InputRequired)
	setBool(&c.Manage, in.Manage)
	setBool(&c.Enabled, in.Enabled)

	if c.Input == "" {
		c.InputRequired = false
	}

	return c.validate()
}

// setTrimmed sets *dst to src, trimmed, when src is given.
func setTrimmed(dst, src *string) {
	if src != nil {
		*dst = strings.TrimSpace(*src)
	}
}

// setBool sets *dst to src when src is given.
func setBool(dst, src *bool) {
	if src != nil {
		*dst = *src
	}
}

// validate checks a command against what Discord accepts.
func (c *CustomCommand) validate() error {
	if !commandNamePattern.MatchString(c.Name) {
		return fmt.Errorf("%w: the name must be 1 to 32 lower-case letters, digits, - or _", ErrInvalidCustomCommand)
	}

	if n := utf8.RuneCountInString(c.Description); n == 0 || n > maxCommandDescriptionLen {
		return fmt.Errorf("%w: a description of 1 to %d characters is required", ErrInvalidCustomCommand, maxCommandDescriptionLen)
	}

	if utf8.RuneCountInString(c.Input) > maxCommandDescriptionLen {
		return fmt.Errorf("%w: the input's description takes at most %d characters", ErrInvalidCustomCommand, maxCommandDescriptionLen)
	}

	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("%w: the url must be an absolute http or https URL", ErrInvalidCustomCommand)
	}

	return nil
}

// CommandUser is who ran a custom command.
type CommandUser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Where a custom command was run from.
const (
	CommandViaSlash  = "slash"
	CommandViaPrefix = "prefix"
	CommandViaTest   = "test"
)

// CommandCall is the body the bot posts to a custom command's URL.
type CommandCall struct {
	Command   string      `json:"command"`
	Input     string      `json:"input"`
	User      CommandUser `json:"user"`
	GuildID   string      `json:"guild_id,omitempty"`
	ChannelID string      `json:"channel_id,omitempty"`
	Via       string      `json:"via"`
	SentAt    time.Time   `json:"sent_at"`
}

// CommandReply is what a custom command's service answered.
type CommandReply struct {
	Status int `json:"status"`
	// Content is the text to post, already cut to what Discord takes. Empty
	// means the service answered with nothing to say.
	Content string `json:"content"`
}

// TruncateReply cuts s to MaxCommandReplyLen characters, marking the cut.
func TruncateReply(s string) string {
	if utf8.RuneCountInString(s) <= MaxCommandReplyLen {
		return s
	}

	runes := []rune(s)

	return string(runes[:MaxCommandReplyLen-1]) + "…"
}
