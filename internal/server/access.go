package server

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"time"
)

// redeemPath exchanges the one-time code of an access link for the API token.
// It is the only API route that works without the token.
const redeemPath = "/api/auth/redeem"

type accessCode struct {
	expires time.Time // zero: valid while the server runs
	onUse   func()
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// AccessLink returns a link to the web UI that signs in one browser, once. The
// code is in the URL fragment, which browsers do not send to servers. A ttl of
// zero keeps the link valid while the server runs. onUse, if set, runs after
// the link has been used.
func (a *App) AccessLink(baseURL string, ttl time.Duration, onUse func()) string {
	c := accessCode{onUse: onUse}
	if ttl > 0 {
		c.expires = time.Now().Add(ttl)
	}
	code := randomHex(24)
	a.codeMu.Lock()
	defer a.codeMu.Unlock()
	if a.codes == nil {
		a.codes = map[string]accessCode{}
	}
	a.codes[code] = c
	return baseURL + "/#code=" + code
}

func (a *App) handleRedeem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	a.codeMu.Lock()
	c, ok := a.codes[body.Code]
	delete(a.codes, body.Code)
	a.codeMu.Unlock()
	if !ok || !c.expires.IsZero() && time.Now().After(c.expires) {
		writeErr(w, http.StatusUnauthorized, "this link was already used or has expired")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": a.Token})
	if c.onUse != nil {
		c.onUse()
	}
}
