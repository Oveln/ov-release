package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const sessionName = "ov_release_session"
const lifetime = 12 * time.Hour

func newSecret() (string, [32]byte) {
	var raw [32]byte
	rand.Read(raw[:])
	value := hex.EncodeToString(raw[:])
	return value, sha256.Sum256([]byte(value))
}

func (app *server) cookie(out http.ResponseWriter, value string, age int) {
	http.SetCookie(out, &http.Cookie{Name: sessionName, Value: value, Path: "/api", HttpOnly: true, Secure: app.secure, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

func (app *server) login(out http.ResponseWriter, req *http.Request) {
	var input struct{ Username, Password string }
	if !readJSON(out, req, &input) {
		return
	}
	var hash []byte
	if dbError(out, app.db.QueryRow("SELECT password_hash FROM admin").Scan(&hash)) {
		return
	}
	if input.Username != "admin" || len(input.Password) > 72 || bcrypt.CompareHashAndPassword(hash, []byte(input.Password)) != nil {
		fail(out, 401, "账号或密码错误")
		return
	}
	value, digest := newSecret()
	app.mu.Lock()
	if app.sessions == nil {
		app.sessions = make(map[[32]byte]time.Time)
	}
	for key, expires := range app.sessions {
		if !time.Now().Before(expires) {
			delete(app.sessions, key)
		}
	}
	app.sessions[digest] = time.Now().Add(lifetime)
	app.mu.Unlock()
	app.cookie(out, value, int(lifetime.Seconds()))
	respond(out, 200, map[string]string{"username": "admin"})
}

func (app *server) logout(out http.ResponseWriter, req *http.Request) {
	if cookie, err := req.Cookie(sessionName); err == nil {
		app.mu.Lock()
		delete(app.sessions, sha256.Sum256([]byte(cookie.Value)))
		app.mu.Unlock()
	}
	app.cookie(out, "", -1)
	out.WriteHeader(204)
}

func (app *server) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(out http.ResponseWriter, req *http.Request) {
		cookie, err := req.Cookie(sessionName)
		if err == nil {
			app.mu.Lock()
			expires := app.sessions[sha256.Sum256([]byte(cookie.Value))]
			app.mu.Unlock()
			if time.Now().Before(expires) {
				next(out, req)
				return
			}
		}
		fail(out, 401, "请登录管理员账号")
	}
}

func (app *server) token(out http.ResponseWriter, req *http.Request) {
	var digest []byte
	var value string
	if req.Method == http.MethodPost {
		secret, hash := newSecret()
		value, digest = secret, hash[:]
	}
	result, err := app.db.Exec("UPDATE resources SET token_hash=? WHERE slug=?", digest, req.PathValue("resource"))
	if dbError(out, err) {
		return
	}
	count, err := result.RowsAffected()
	if dbError(out, err) {
		return
	}
	if count == 0 {
		fail(out, 404, "资源不存在")
		return
	}
	respond(out, 200, map[string]string{"token": value})
}
