package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestBrowserPresentationNegotiation(t *testing.T) {
	for _, tc := range []struct{ header, cookie, want string }{
		{"en-US,en;q=0.9,de;q=0.8", "", "en"},
		{"fr,en;q=0.5,de;q=0.9", "", "de"},
		{"en;q=0,de;q=0.8", "", "de"},
		{"en;q=NaN", "", "de"},
		{"en;q=1.5", "", "de"},
		{"en", languageCookie + "=de", "de"},
		{"de", languageCookie + "=en", "en"},
		{"en", languageCookie + "=en; " + languageCookie + "=de", "en"},
		{"en", languageCookie + "=<script>", "en"},
		{strings.Repeat("en,", 300), "", "de"},
	} {
		r := httptest.NewRequest("GET", "https://localhost/admin/login", nil)
		r.Header.Set("Accept-Language", tc.header)
		r.Header.Set("Cookie", tc.cookie)
		if got := browserLanguage(r); got != tc.want {
			t.Errorf("%q: %s", tc.header, got)
		}
	}
	v := browserView{Language: "en"}
	if v.Text("Aufträge") != "Jobs" || v.Number(1234567) != "1,234,567" || !strings.Contains(v.Date(time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)), "28 Oct 2026") {
		t.Fatal("English presentation incomplete")
	}
}

func TestBrowserEnglishAndThemeUseSameAuthorization(t *testing.T) {
	f := liveBrowserFixture(t)
	client := f.client(t, "operator")
	r, _ := http.NewRequest("POST", f.URL+"/admin/login", nil)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", f.URL)
	res, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	cookies := res.Cookies()
	res.Body.Close()
	if res.StatusCode != 303 {
		t.Fatal(res.StatusCode)
	}
	for _, path := range []string{"/admin/overview", "/admin/jobs", "/admin/identities", "/admin/jobs?q=bad!"} {
		r, _ = http.NewRequest("GET", f.URL+path, nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		r.AddCookie(&http.Cookie{Name: languageCookie, Value: "en"})
		r.AddCookie(&http.Cookie{Name: themeCookie, Value: "light"})
		res, err = client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(res.Body)
		res.Body.Close()
		body := string(data)
		if !strings.Contains(body, `lang="en"`) || !strings.Contains(body, `data-theme="light"`) || strings.Contains(body, "Betriebsübersicht") {
			t.Fatal("locale/theme not applied", path)
		}
		switch path {
		case "/admin/overview":
			if res.StatusCode != 200 || strings.Contains(body, ">hidden<") || strings.Contains(body, `data-energy`) || !strings.Contains(body, `data-queued="1"`) {
				t.Fatal("overview scope or aggregate", res.StatusCode)
			}
		case "/admin/identities":
			if res.StatusCode != 403 || !strings.Contains(body, "requires administrator privileges") {
				t.Fatal("translated denial missing", res.StatusCode)
			}
		case "/admin/jobs?q=bad!":
			if res.StatusCode != 400 || !strings.Contains(body, "Search requires a public ID") {
				t.Fatal("translated validation missing")
			}
		}
	}
	// Appearance cookies alone never establish a session, even with a valid cert.
	r, _ = http.NewRequest("GET", f.URL+"/admin/overview", nil)
	r.AddCookie(&http.Cookie{Name: languageCookie, Value: "en"})
	res, err = client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 {
		t.Fatal("appearance authenticated request")
	}
}

// Keep translated UI copy complete as templates and server error paths evolve.
func TestBrowserEnglishCatalogueCoversAllUIPaths(t *testing.T) {
	templates, err := browserAssets.ReadDir("web")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range templates {
		if !strings.HasSuffix(entry.Name(), ".html") {
			continue
		}
		template, err := browserAssets.ReadFile("web/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range regexp.MustCompile(`\$\.Text "([^"\n]*)"`).FindAllStringSubmatch(string(template), -1) {
			if browserEnglish[match[1]] == "" {
				t.Errorf("missing template translation: %s: %s", entry.Name(), match[1])
			}
		}
	}
	check := func(node ast.Node) {
		ast.Inspect(node, func(n ast.Node) bool {
			if literal, ok := n.(*ast.BasicLit); ok && literal.Kind == token.STRING {
				value, err := strconv.Unquote(literal.Value)
				if err == nil && value != "" && browserEnglish[value] == "" {
					t.Errorf("missing handler translation: %s", value)
				}
			}
			return true
		})
	}
	files, err := filepath.Glob("browser*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.AssignStmt:
				for _, lhs := range n.Lhs {
					if field, ok := lhs.(*ast.SelectorExpr); ok && contains([]string{"Title", "Error", "Notice", "Columns", "Submit"}, field.Sel.Name) {
						for _, rhs := range n.Rhs {
							check(rhs)
						}
					}
				}
			case *ast.CallExpr:
				if name, ok := n.Fun.(*ast.Ident); ok {
					if name.Name == "fail" {
						check(n)
					}
					if name.Name == "setError" && len(n.Args) == 2 {
						check(n.Args[1])
					}
				}
				if method, ok := n.Fun.(*ast.SelectorExpr); ok && method.Sel.Name == "Text" && len(n.Args) == 1 {
					check(n.Args[0])
				}
			case *ast.KeyValueExpr:
				if key, ok := n.Key.(*ast.Ident); ok && contains([]string{"Label", "Hint", "Description", "FactsLabel"}, key.Name) {
					check(n.Value)
				}
			case *ast.FuncDecl:
				if n.Name.Name == "workspaceTitle" || n.Name.Name == "configurationTitle" {
					ast.Inspect(n.Body, func(child ast.Node) bool {
						if ret, ok := child.(*ast.ReturnStmt); ok {
							for _, value := range ret.Results {
								check(value)
							}
						}
						return true
					})
				}
			}
			return true
		})
	}
}

func TestBrowserPaletteCookieIsAllowlisted(t *testing.T) {
	for value, want := range map[string]string{"": "kobalt", "tanne": "tanne", "pflaume": "pflaume", "graphit": "graphit", "kobalt": "kobalt", "evil\"><x": "kobalt", "TANNE": "kobalt", "slate": "kobalt", "nord": "kobalt", "tokyo": "kobalt"} {
		r, _ := http.NewRequest("GET", "/admin/overview", nil)
		if value != "" {
			r.AddCookie(&http.Cookie{Name: paletteCookie, Value: value})
		}
		if got := browserPalette(r); got != want {
			t.Fatalf("cookie %q: got %q want %q", value, got, want)
		}
	}
	r, _ := http.NewRequest("GET", "/admin/overview", nil)
	r.AddCookie(&http.Cookie{Name: paletteCookie, Value: "tanne"})
	r.AddCookie(&http.Cookie{Name: paletteCookie, Value: "pflaume"})
	if got := browserPalette(r); got != "kobalt" {
		t.Fatalf("duplicate cookies must fall back, got %q", got)
	}
}
