package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie   = "nserv_session"
	sessionDuration = 30 * 24 * time.Hour
	maxFailures     = 5
	failureWindow   = 15 * time.Minute
)

type failures struct {
	count int
	since time.Time
}

// Auth protects the interface with one password. A session is a signed expiry date: it survives a
// restart, and changing the password ends them all.
type Auth struct {
	password [sha256.Size]byte
	key      []byte
	now      func() time.Time

	mu       sync.Mutex
	failures map[string]failures
}

func NewAuth(password string) *Auth {
	mac := hmac.New(sha256.New, []byte(password))
	mac.Write([]byte("nserv-web session key"))
	return &Auth{
		password: sha256.Sum256([]byte(password)),
		key:      mac.Sum(nil),
		now:      time.Now,
		failures: make(map[string]failures),
	}
}

func (a *Auth) sign(expiry string) string {
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(expiry))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *Auth) LoggedIn(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	expiry, signature, _ := strings.Cut(cookie.Value, ".")
	if !hmac.Equal([]byte(signature), []byte(a.sign(expiry))) {
		return false
	}
	seconds, err := strconv.ParseInt(expiry, 10, 64)
	return err == nil && a.now().Before(time.Unix(seconds, 0))
}

// Login checks the password. It always refuses an address that failed too many times.
func (a *Auth) Login(w http.ResponseWriter, r *http.Request, password string) (ok, blocked bool) {
	address, now := clientAddress(r), a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, f := range a.failures {
		if now.Sub(f.since) > failureWindow {
			delete(a.failures, key)
		}
	}
	f, known := a.failures[address]
	if f.count >= maxFailures {
		return false, true
	}
	given := sha256.Sum256([]byte(password))
	if subtle.ConstantTimeCompare(given[:], a.password[:]) != 1 {
		if !known {
			f.since = now
		}
		f.count++
		a.failures[address] = f
		return false, f.count >= maxFailures
	}
	delete(a.failures, address)
	expiry := now.Add(sessionDuration)
	value := strconv.FormatInt(expiry.Unix(), 10)
	http.SetCookie(w, a.cookie(r, value+"."+a.sign(value), int(sessionDuration.Seconds())))
	return true, false
}

func (a *Auth) Logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, a.cookie(r, "", -1))
}

func (a *Auth) cookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteStrictMode,
	}
}

// The SSH tunnel is plain HTTP on localhost, Traefik adds the header.
func isHTTPS(r *http.Request) bool { return r.Header.Get("X-Forwarded-Proto") == "https" }

// clientAddress trusts the last address of the header, which Traefik adds itself. Without Traefik,
// only this machine can connect.
func clientAddress(r *http.Request) string {
	if header := r.Header.Get("X-Forwarded-For"); header != "" {
		return strings.TrimSpace(header[strings.LastIndex(header, ",")+1:])
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}
