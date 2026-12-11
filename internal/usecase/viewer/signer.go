package viewer

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

// signerDomain separates the media-URL key from the viewer key it is derived
// from, so the signature never doubles as anything else the key could unlock.
const signerDomain = "sendmemes/viewer-media/v1"

// DefaultMediaURLWindow is the signer's expiry granularity. A URL is valid for
// between one and two windows, and every URL minted inside one window is
// byte-identical — which is what lets the phone's HTTP cache recognize a
// thumbnail it already holds instead of downloading it again.
const DefaultMediaURLWindow = 12 * time.Hour

// Signer mints and checks the self-authorizing media URLs the viewer hands to
// <img> and <video>, which cannot send a credential header of their own.
type Signer struct {
	key    []byte
	window time.Duration
	now    func() time.Time
}

// NewSigner derives the signing key from the viewer credential, so rotating
// VIEWER_API_KEY also revokes every media URL in circulation. An empty
// credential yields a signer that verifies nothing.
func NewSigner(viewerKey string, window time.Duration) *Signer {
	if window <= 0 {
		window = DefaultMediaURLWindow
	}
	s := &Signer{window: window, now: time.Now}

	if viewerKey != "" {
		mac := hmac.New(sha256.New, []byte(viewerKey))
		mac.Write([]byte(signerDomain))
		s.key = mac.Sum(nil)
	}
	return s
}

// Sign returns the expiry (unix seconds) and signature for one file+variant.
func (s *Signer) Sign(imageID int, variant entity.MediaVariant) (exp int64, sig string) {
	w := int64(s.window / time.Second)
	exp = (s.now().Unix()/w + 2) * w

	return exp, s.mac(imageID, variant, exp)
}

// Verify reports whether sig authorizes imageID+variant and has not expired.
func (s *Signer) Verify(imageID int, variant entity.MediaVariant, exp int64, sig string) bool {
	if len(s.key) == 0 || sig == "" || s.now().Unix() >= exp {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(s.mac(imageID, variant, exp)))
}

func (s *Signer) mac(imageID int, variant entity.MediaVariant, exp int64) string {
	if len(s.key) == 0 {
		return ""
	}
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(strconv.Itoa(imageID) + ":" + string(variant) + ":" + strconv.FormatInt(exp, 10)))
	// 128 bits is plenty for a URL token and keeps grid URLs short.
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
}
