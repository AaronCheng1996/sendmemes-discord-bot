package persistent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// CustomCommandsRepo stores the Discord commands added from the dashboard.
type CustomCommandsRepo struct {
	*postgres.Postgres
}

// NewCustomCommandsRepo -.
func NewCustomCommandsRepo(pg *postgres.Postgres) *CustomCommandsRepo {
	return &CustomCommandsRepo{Postgres: pg}
}

const customCommandColumns = `id, name, description, url, secret, input, input_required, manage, enabled,
	last_status, last_error, last_called_at, created_at, updated_at`

// uniqueViolation is Postgres's code for a duplicate key.
const uniqueViolation = "23505"

func scanCustomCommand(row pgx.Row) (entity.CustomCommand, error) {
	var c entity.CustomCommand
	if err := row.Scan(&c.ID, &c.Name, &c.Description, &c.URL, &c.Secret, &c.Input, &c.InputRequired, &c.Manage,
		&c.Enabled, &c.LastStatus, &c.LastError, &c.LastCalledAt, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return entity.CustomCommand{}, err
	}

	return c, nil
}

// nameTaken turns a duplicate name into the validation error the dashboard
// shows.
func nameTaken(err error, name string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return fmt.Errorf("%w: a command called %q already exists", entity.ErrInvalidCustomCommand, name)
	}

	return err
}

// List returns every command, by name.
func (r *CustomCommandsRepo) List(ctx context.Context) ([]entity.CustomCommand, error) {
	rows, err := r.Pool.Query(ctx, `SELECT `+customCommandColumns+` FROM custom_commands ORDER BY name ASC`)
	if err != nil {
		return nil, fmt.Errorf("CustomCommandsRepo - List: %w", err)
	}
	defer rows.Close()

	out := make([]entity.CustomCommand, 0)

	for rows.Next() {
		c, scanErr := scanCustomCommand(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("CustomCommandsRepo - List - Scan: %w", scanErr)
		}

		out = append(out, c)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("CustomCommandsRepo - List - rows.Err: %w", err)
	}

	return out, nil
}

// Get returns one command.
func (r *CustomCommandsRepo) Get(ctx context.Context, id int64) (entity.CustomCommand, bool, error) {
	c, err := scanCustomCommand(r.Pool.QueryRow(ctx, `SELECT `+customCommandColumns+` FROM custom_commands WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.CustomCommand{}, false, nil
	}

	if err != nil {
		return entity.CustomCommand{}, false, fmt.Errorf("CustomCommandsRepo - Get: %w", err)
	}

	return c, true, nil
}

// Create inserts a command.
func (r *CustomCommandsRepo) Create(ctx context.Context, c *entity.CustomCommand) (entity.CustomCommand, error) {
	out, err := scanCustomCommand(r.Pool.QueryRow(ctx,
		`INSERT INTO custom_commands (name, description, url, secret, input, input_required, manage, enabled)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+customCommandColumns,
		c.Name, c.Description, c.URL, c.Secret, c.Input, c.InputRequired, c.Manage, c.Enabled))
	if err != nil {
		return entity.CustomCommand{}, fmt.Errorf("CustomCommandsRepo - Create: %w", nameTaken(err, c.Name))
	}

	return out, nil
}

// Update writes a command's settings and secret.
func (r *CustomCommandsRepo) Update(ctx context.Context, c *entity.CustomCommand) (entity.CustomCommand, error) {
	out, err := scanCustomCommand(r.Pool.QueryRow(ctx,
		`UPDATE custom_commands SET name = $2, description = $3, url = $4, secret = $5, input = $6,
		 input_required = $7, manage = $8, enabled = $9, updated_at = NOW()
		 WHERE id = $1 RETURNING `+customCommandColumns,
		c.ID, c.Name, c.Description, c.URL, c.Secret, c.Input, c.InputRequired, c.Manage, c.Enabled))
	if err != nil {
		return entity.CustomCommand{}, fmt.Errorf("CustomCommandsRepo - Update: %w", nameTaken(err, c.Name))
	}

	return out, nil
}

// Delete removes a command.
func (r *CustomCommandsRepo) Delete(ctx context.Context, id int64) (bool, error) {
	tag, err := r.Pool.Exec(ctx, `DELETE FROM custom_commands WHERE id = $1`, id)
	if err != nil {
		return false, fmt.Errorf("CustomCommandsRepo - Delete: %w", err)
	}

	return tag.RowsAffected() > 0, nil
}

// SaveCall records how the latest call went. It leaves updated_at alone:
// that is when the dashboard last changed the command.
func (r *CustomCommandsRepo) SaveCall(ctx context.Context, id int64, status int, errText string, at time.Time) error {
	if _, err := r.Pool.Exec(ctx,
		`UPDATE custom_commands SET last_status = $2, last_error = $3, last_called_at = $4 WHERE id = $1`,
		id, status, errText, at); err != nil {
		return fmt.Errorf("CustomCommandsRepo - SaveCall: %w", err)
	}

	return nil
}
