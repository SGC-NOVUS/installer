package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMatchAcceptLanguage(t *testing.T) {
	cases := []struct {
		header string
		want   string
	}{
		{"ru-RU,ru;q=0.9,en-US;q=0.8,en;q=0.7", "ru"},
		{"uk-UA,ru;q=0.8,en;q=0.5", "ru"},
		{"en-US,en;q=0.9,ru;q=0.5", "en"},
		{"de-DE,fr;q=0.9", "en"},
		{"", "en"},
	}
	for _, tc := range cases {
		if got := matchAcceptLanguage(tc.header); got != tc.want {
			t.Errorf("matchAcceptLanguage(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}

func TestIndexInjectsClientLanguageAndNoTranslate(t *testing.T) {
	srv, err := New(Config{Address: "127.0.0.1:0", Token: "test-token-123"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/?token=test-token-123", nil)
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en-US;q=0.8")
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Language"); got != "ru" {
		t.Errorf("Content-Language = %q, want ru", got)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<html lang="ru" translate="no" class="h-full dark notranslate">`,
		`<meta name="google" content="notranslate">`,
		`<meta http-equiv="content-language" content="ru">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index.html missing %s", want)
		}
	}
}
