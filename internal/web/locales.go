package web

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
)

//go:embed locales/*.json
var localeFiles embed.FS

func supportedLocales() []string {
	entries, err := fs.ReadDir(localeFiles, "locales")
	if err != nil {
		return []string{"en"}
	}
	langs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		lang := strings.ToLower(strings.TrimSuffix(entry.Name(), ".json"))
		if lang != "" {
			langs = append(langs, lang)
		}
	}
	sort.Strings(langs)
	if len(langs) == 0 {
		return []string{"en"}
	}
	return langs
}

func (s *Server) handleLocale(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	lang, err := normalizeLocaleName(strings.TrimPrefix(r.URL.Path, "/api/locales/"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	payload, err := fs.ReadFile(localeFiles, "locales/"+lang+".json")
	if err != nil {
		http.Error(w, "locale_not_found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Language", lang)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func normalizeLocaleName(raw string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	normalized = strings.Trim(normalized, "/")
	if normalized == "" {
		return "", fmt.Errorf("locale_required")
	}

	for _, separator := range []string{"-", "_"} {
		if base, _, ok := strings.Cut(normalized, separator); ok {
			normalized = base
			break
		}
	}

	if slices.Contains(supportedLocales(), normalized) {
		return normalized, nil
	}
	return "", fmt.Errorf("locale_not_supported")
}

// matchPreferredLocale resolves the best supported locale from explicit query
// param, cookie, or RFC 7231 Accept-Language header.
func matchPreferredLocale(r *http.Request) string {
	for _, candidate := range []string{
		r.URL.Query().Get("lang"),
		cookieValue(r, "novus_installer_lang"),
	} {
		if lang, err := normalizeLocaleName(candidate); err == nil {
			return lang
		}
	}
	return matchAcceptLanguage(r.Header.Get("Accept-Language"))
}

func matchAcceptLanguage(header string) string {
	type langPref struct {
		tag string
		q   float64
		idx int
	}
	parts := strings.Split(header, ",")
	prefs := make([]langPref, 0, len(parts))
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tag := part
		q := 1.0
		if base, params, ok := strings.Cut(part, ";"); ok {
			tag = strings.TrimSpace(base)
			for _, p := range strings.Split(params, ";") {
				p = strings.TrimSpace(p)
				if strings.HasPrefix(strings.ToLower(p), "q=") {
					if parsed, err := strconv.ParseFloat(strings.TrimSpace(p[2:]), 64); err == nil {
						q = parsed
					}
				}
			}
		}
		if q <= 0 {
			continue
		}
		prefs = append(prefs, langPref{tag: tag, q: q, idx: i})
	}
	sort.SliceStable(prefs, func(i, j int) bool {
		if prefs[i].q != prefs[j].q {
			return prefs[i].q > prefs[j].q
		}
		return prefs[i].idx < prefs[j].idx
	})
	for _, p := range prefs {
		if lang, err := normalizeLocaleName(p.tag); err == nil {
			return lang
		}
	}
	return "en"
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(c.Value)
}
