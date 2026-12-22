// Package badges is the module for custom emoji badges next to user names,
// granted by the admin.
package badges

import (
	"errors"
	"strings"
	"unicode/utf8"

	"go.mauve.xchunk.org/orbit/internal/httpx"
)

var (
	ErrNotFound      = errors.New("the user has no badge")
	ErrAlreadyExists = errors.New("the user already has a badge")
)

const maxDescription = 200

// Badge links a user to a custom emoji shown next to their name.
type Badge struct {
	UserID int64 `json:"user_id"`
	look
}

// look is the part of a badge that other users see.
type look struct {
	EmojiID     int64  `json:"emoji_id"`
	Description string `json:"description"`
}

// normalize trims the description and checks every field. An empty
// description means the client shows no tooltip.
func (b *Badge) normalize() error {
	b.Description = strings.TrimSpace(b.Description)
	switch {
	case b.UserID <= 0:
		return httpx.InvalidRequest("user_id: must be positive")
	case b.EmojiID <= 0:
		return httpx.InvalidRequest("emoji_id: must be positive")
	case utf8.RuneCountInString(b.Description) > maxDescription:
		return httpx.InvalidRequest("description: too long, max %d characters", maxDescription)
	}
	return nil
}
