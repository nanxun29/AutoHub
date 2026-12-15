package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestActiveSessionRenewal(t *testing.T) {
	app := &server{admin: randomID(), secure: true}
	router := app.routes("")
	call := func(method, path, session, origin string, want int) []*http.Cookie {
		t.Helper()
		req := httptest.NewRequest(method, "https://example.org/api/v1/session"+path, nil)
		req.Header.Set("Origin", origin)
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "autohub_session", Value: session})
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d", method, path, w.Code, want)
		}
		cookies := w.Result().Cookies()
		if want != 204 && len(cookies) > 0 {
			t.Fatal("rejected request set a cookie")
		}
		return cookies
	}
	call("POST", "/refresh", "", "", 401)
	call("POST", "/refresh", "invalid", "", 401)
	call("POST", "/refresh", app.sessionToken(), "https://other.example.org", 403)
	cookies := call("POST", "/refresh", app.sessionToken(), "https://example.org", 204)
	if len(cookies) != 1 {
		t.Fatal("expected one renewed cookie")
	}
	c := cookies[0]
	if c.Name != "autohub_session" || c.Value != app.sessionToken() || c.MaxAge != 8*3600 || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/api/v1" {
		t.Fatal("unexpected session cookie settings")
	}
	logout := call("DELETE", "", c.Value, "", 204)
	if len(logout) != 1 || logout[0].MaxAge >= 0 {
		t.Fatal("logout did not clear cookie")
	}
}
