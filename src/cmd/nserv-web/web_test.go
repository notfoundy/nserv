package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"nserv/internal/metrics"
	"nserv/internal/nserv"
	"nserv/internal/nserv/nservtest"
)

const testPassword = "correct horse battery"

const fakeNserv = `#!/bin/sh
cd "$(dirname "$0")"
echo "$*" >>calls
case "$*" in
"save list"*) echo '{"games":[{"name":"palworld","saves":[
	{"id":"default","label":"main","active":true,"backups":[{"file":"20270101-050000.tar.gz","bytes":2048,"time":1798779600}]},
	{"id":"0123abcd","label":"Léa <b> & \"co\" #2","active":false,"backups":[]}]}]}' ;;
"save export palworld 0123abcd") echo "✗ The save of palworld is empty." >&2; exit 1 ;;
"save export"*) echo archive ;;
"save import"*) cat >import ;;
"restore"*) echo "» Stopping"; echo "✗ Cannot stop palworld." >&2
	printf '→ See <why>:\n  $ nserv logs "a b"\n' >&2; exit 1 ;;
"save use"*) sleep 1 ;;
esac
`

// fakeDaemon is nservd. What it says can change during a test.
type fakeDaemon struct {
	dir   string
	stats string
	down  bool
	state string   // the start of the state, this one if empty: palworld is active, nothing is in progress
	since []string // asked with the logs

	operations nservtest.Operations
}

func (d *fakeDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case d.down:
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":"Docker <is> down"}`)
	case r.URL.Path == "/v1/status":
		state := cmp.Or(d.state, `"busy":false,"active":"palworld","operation":null`)
		if last := d.operations.Last(); last != nil && d.state == "" {
			content, _ := json.Marshal(last)
			if last.Result == nserv.ResultRunning {
				state = `"busy":true,"active":"palworld","operation":` + string(content)
			} else {
				state += `,"last":` + string(content)
			}
		}
		fmt.Fprintf(w, `{`+state+`,"games":[
			{"name":"palworld","label":"Pal & World","icon":"%[1]s/icon.jpg","cover":"%[1]s/cover.jpg","state":"running","health":"healthy","restarts":0,"started":"2027-01-01T10:00:00.5Z","stats":%[2]s},
			{"name":"windrose","state":"absent","health":"none","restarts":0}]}`, d.dir, d.stats)
	case r.URL.Path == "/v1/games/palworld/logs":
		d.since = append(d.since, r.URL.Query().Get("since"))
		io.WriteString(w, "2027-01-02T11:10:52Z LogNet: Warning: <script>alert(1)</script>\n")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type site struct {
	t      *testing.T
	daemon *fakeDaemon
	dir    string
	server *httptest.Server
	client *http.Client
	app    *App
}

func newSite(t *testing.T) *site {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "nserv")
	if err := os.WriteFile(path, []byte(fakeNserv), 0o755); err != nil {
		t.Fatal(err)
	}
	daemon := &fakeDaemon{dir: dir, stats: `{"players":null,"max":null}`}
	daemon.operations.Next = daemon
	client := &nserv.Client{Path: path, LogPath: filepath.Join(dir, "log"), Socket: nservtest.Serve(t, &daemon.operations)}
	app, err := NewApp(client, NewAuth(testPassword), dir)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(app.Handler())
	t.Cleanup(server.Close)
	// Starts a background command that may outlive a test otherwise.
	t.Cleanup(func() { waitOperation(t, app) })
	browser := server.Client()
	browser.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &site{t, daemon, dir, server, browser, app}
}

func waitOperation(t *testing.T, app *App) {
	for range 100 {
		app.operationMu.Lock()
		running := app.operation.Running
		app.operationMu.Unlock()
		if !running {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("the operation never ends")
}

// cookie is a valid session.
func (s *site) cookie() *http.Cookie {
	w := httptest.NewRecorder()
	s.app.auth.Login(w, httptest.NewRequest("POST", "/login", nil), testPassword)
	return w.Result().Cookies()[0]
}

func (s *site) do(method, path string, body io.Reader, header map[string]string) (*http.Response, string) {
	s.t.Helper()
	r, err := http.NewRequest(method, s.server.URL+path, body)
	if err != nil {
		s.t.Fatal(err)
	}
	r.AddCookie(s.cookie())
	for name, value := range header {
		r.Header.Set(name, value)
	}
	response, err := s.client.Do(r)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	content, _ := io.ReadAll(response.Body)
	return response, string(content)
}

func (s *site) post(path string, form url.Values) string {
	s.t.Helper()
	_, body := s.do("POST", path, strings.NewReader(form.Encode()),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "HX-Request": "true"})
	return body
}

func (s *site) file(name string) string {
	content, _ := os.ReadFile(filepath.Join(s.dir, name))
	return string(content)
}

func (s *site) called(command string) bool {
	return strings.Contains("\n"+s.file("calls"), "\n"+command+"\n")
}

func TestEverythingNeedsALogin(t *testing.T) {
	s := newSite(t)
	for _, target := range []string{"GET /", "GET /live", "GET /monitoring", "GET /games/palworld/saves", "GET /games/palworld/cover", "GET /games/palworld/icon", "POST /stop",
		"GET /games/palworld/saves/default/export", "POST /games/palworld/saves/import"} {
		method, path, _ := strings.Cut(target, " ")
		r, _ := http.NewRequest(method, s.server.URL+path, nil)
		response, err := s.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/login" {
			t.Errorf("%s: got %s", target, response.Status)
		}
	}
	if calls := s.file("calls"); calls != "" {
		t.Errorf("nserv was called: %s", calls)
	}
}

func TestSession(t *testing.T) {
	auth := NewAuth(testPassword)
	now := time.Now()
	auth.now = func() time.Time { return now }
	w := httptest.NewRecorder()
	login := httptest.NewRequest("POST", "/login", nil)
	login.Header.Set("X-Forwarded-Proto", "https")
	if ok, _ := auth.Login(w, login, testPassword); !ok {
		t.Fatal("the password should be accepted")
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("unsafe cookie: %v", cookie)
	}
	loggedIn := func(a *Auth, value string) bool {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: value})
		return a.LoggedIn(r)
	}
	if !loggedIn(auth, cookie.Value) {
		t.Error("the session should be valid")
	}
	if !loggedIn(NewAuth(testPassword), cookie.Value) {
		t.Error("the session should survive a restart")
	}
	if loggedIn(NewAuth("another password"), cookie.Value) {
		t.Error("a new password should end the sessions")
	}
	for _, forged := range []string{"", ".", "9" + cookie.Value, "99999999999."} {
		if loggedIn(auth, forged) {
			t.Errorf("accepted: %q", forged)
		}
	}
	now = now.Add(sessionDuration + time.Second)
	if loggedIn(auth, cookie.Value) {
		t.Error("the session should expire")
	}
}

func TestLoginAttempts(t *testing.T) {
	auth := NewAuth(testPassword)
	now := time.Now()
	auth.now = func() time.Time { return now }
	login := func(address, password string) bool {
		r := httptest.NewRequest("POST", "/login", nil)
		// The first address is made up by the client, the last one comes from Traefik.
		r.Header.Set("X-Forwarded-For", now.String()+", "+address)
		ok, _ := auth.Login(httptest.NewRecorder(), r, password)
		return ok
	}
	for range maxFailures {
		login("1.1.1.1", "wrong")
	}
	if login("1.1.1.1", testPassword) {
		t.Error("the address should be blocked")
	}
	if !login("2.2.2.2", testPassword) {
		t.Error("another address should not be blocked")
	}
	now = now.Add(failureWindow + time.Second)
	if !login("1.1.1.1", testPassword) {
		t.Error("the block should end")
	}
}

func TestOtherSitesAreRefused(t *testing.T) {
	s := newSite(t)
	response, _ := s.do("POST", "/stop", nil, map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"})
	if response.StatusCode != http.StatusForbidden || s.called("stop") {
		t.Errorf("got %s", response.Status)
	}
}

func TestPages(t *testing.T) {
	s := newSite(t)
	for _, image := range []string{"cover", "icon"} {
		if err := os.WriteFile(filepath.Join(s.dir, image+".jpg"), []byte(image+" content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		path string
		code int
		want []string
	}{
		{"/", 200, []string{"Pal &amp; World", "Running", "Stop Pal &amp; World and start Windrose?",
			`src="/games/palworld/cover"`, `src="/games/windrose/cover"`, `id="dot-palworld" class="phase running"`}},
		{"/live", 200, []string{`id="dot-palworld" hx-swap-oob="true" class="phase running"`}},
		{"/games/palworld/cover", 200, []string{"cover content"}},
		{"/games/palworld/icon", 200, []string{"icon content"}},
		{"/games/nothing/cover", 404, nil},
		{"/games/nothing/icon", 404, nil},
		{"/games/palworld", 303, nil},
		{"/games/palworld/saves", 200, []string{"<h1>Pal &amp; World</h1>", `src="/games/palworld/cover"`, `href="/games/palworld/backups"`,
			"In use", "1 backup<", "/games/palworld/saves/0123abcd/use", "<h2>Léa &lt;b&gt; &amp; &#34;co&#34; #2</h2>"}},
		{"/games/palworld/backups", 200, []string{"2 kB", "No backup yet.", "/games/palworld/saves/default/restore",
			"/games/palworld/saves/default/export?backup=20270101-050000.tar.gz"}},
		{"/games/palworld/logs", 200, []string{`<span class="category">Net</span>`, `data-level="warning"`, "&lt;script&gt;", "/static/logs.js"}},
		{"/games/windrose/nothing", 404, nil},
		{"/games/--help/saves", 404, nil},
		{"/nothing", 404, nil},
		{"/static/htmx.min.js", 200, nil},
		{"/static/live.js", 200, nil},
		{"/static/login.js", 200, nil},
		{"/static/logs.js", 200, nil},
		{"/static/monitoring.js", 200, nil},
		{"/static/sidebar.js", 200, nil},
		{"/monitoring", 200, []string{"Busiest thread", "No data.", `href="/games/palworld"`, `src="/games/palworld/icon"`}},
		{"/monitoring?range=nothing", 200, []string{`range=15m" aria-current="page"`}},
	} {
		response, body := s.do("GET", test.path, nil, nil)
		if response.StatusCode != test.code {
			t.Errorf("%s: got %s", test.path, response.Status)
		}
		for _, want := range test.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s: %q is missing from %s", test.path, want, body)
			}
		}
	}
}

func TestLogsRefresh(t *testing.T) {
	s := newSite(t)
	get := func(path string) (*http.Response, string) {
		return s.do("GET", path, nil, map[string]string{"HX-Request": "true"})
	}
	_, body := get("/games/palworld/logs")
	if !slices.Equal(s.daemon.since, []string{""}) {
		t.Error("not all the logs were asked")
	}
	next := regexp.MustCompile(`hx-get="([^"]+since=[^"]+)"`).FindStringSubmatch(body)
	if next == nil {
		t.Fatalf("got %s", body)
	}
	path := html.UnescapeString(next[1])
	response, body := get(path)
	if response.Header.Get("HX-Reswap") != "none" || strings.Contains(body, "log-lines") {
		t.Errorf("the same logs were sent again: %s", body)
	}
	if !slices.Equal(s.daemon.since, []string{"", "2027-01-02T11:10:51.999Z"}) {
		t.Errorf("got %q", s.daemon.since)
	}
	response, body = get(strings.Replace(path, "11:10:52", "11:10:50", 1))
	if response.Header.Get("Logs-Restarted") != "true" || !strings.Contains(body, "alert(1)") {
		t.Errorf("got %v %s", response.Header, body)
	}
}

func TestGamePageWithoutState(t *testing.T) {
	s := newSite(t)
	s.do("GET", "/games/palworld/saves", nil, nil)
	s.daemon.down = true
	_, body := s.do("GET", "/live?game=palworld", nil, nil)
	for _, want := range []string{"is unavailable", "Docker &lt;is&gt; down", "nserv daemon status", "<h1>Pal &amp; World</h1>", "/live?game=palworld"} {
		if !strings.Contains(body, want) {
			t.Errorf("%q is missing from %s", want, body)
		}
	}
}

func TestOperations(t *testing.T) {
	s := newSite(t)
	check := func(body string, wanted ...string) {
		t.Helper()
		for _, want := range wanted {
			if !strings.Contains(body, want) {
				t.Errorf("%q is missing from %s", want, body)
			}
		}
	}
	operations := &s.daemon.operations
	operations.Hold, operations.Output = make(chan struct{}), "» Stopping palworld\n"
	check(s.post("/update?page=palworld", nil), "Updating and restarting…", "running=true", "disabled", "stopping the game",
		"» Stopping palworld", `hx-post="/cancel?operation=1&page=palworld"`)
	check(s.post("/stop", nil), "already running")
	s.post("/cancel?operation=1", nil)
	if s.post("/cancel?operation=../x", nil); operations.Cancels() != 1 {
		t.Errorf("got %d cancellations", operations.Cancels())
	}
	close(operations.Hold)
	response, body := s.do("GET", "/live?game=palworld&running=true", nil, nil)
	if response.Header.Get("HX-Trigger") != "operation-done" || !strings.Contains(body, "Done") {
		t.Errorf("the end is not announced: %s", body)
	}

	for path, want := range map[string]nserv.Request{
		"/stop": {Name: "stop"}, "/restart": {Name: "restart"}, "/games/windrose/start": {Name: "start", Game: "windrose"},
		"/games/palworld/backup": {Name: "backup", Game: "palworld"},
	} {
		s.post(path, nil)
		want.Author = webAuthor
		if got := operations.Requests(); got[len(got)-1] != want {
			t.Errorf("%s: got %+v", path, got[len(got)-1])
		}
	}

	operations.Result = func(record *nserv.Record) {
		record.Game, record.Author, record.Result = "palworld", "nightly <update>", nserv.ResultFailed
		record.Messages = []string{"Cannot stop palworld."}
		record.Hints = []nserv.Hint{{Text: "See <why>:", Command: `nserv logs "a b"`}}
	}
	check(s.post("/stop", nil), "Stopping Pal &amp; World failed", "Cannot stop palworld.", "See &lt;why&gt;:",
		"<code>nserv logs &#34;a b&#34;</code>")
	if body := s.post("/dismiss", nil); strings.Contains(body, "Cannot stop") {
		t.Errorf("got %s", body)
	}
	for result, want := range map[nserv.Result]string{nserv.ResultCancelled: "Cancelled", nserv.ResultSkipped: "Skipped"} {
		operations.Result = func(record *nserv.Record) { record.Result = result }
		check(s.post("/update", nil), want)
	}
}

// The commands on the saves are still the ones of the nserv command.
func TestSaveCommands(t *testing.T) {
	s := newSite(t)
	if body := s.post("/games/palworld/saves/0123abcd/use", nil); !strings.Contains(body, "running=true") || strings.Contains(body, "/cancel") {
		t.Errorf("got %s", body)
	}
	waitOperation(t, s.app)
	s.post("/games/palworld/saves/default/restore?backup=20270101-050000.tar.gz", nil)
	waitOperation(t, s.app)
	_, body := s.do("GET", "/live", nil, nil)
	for _, want := range []string{" failed", "Cannot stop palworld.", "<code>nserv logs &#34;a b&#34;</code>"} {
		if !strings.Contains(body, want) {
			t.Errorf("%q is missing from %s", want, body)
		}
	}
	if body := s.post("/dismiss", nil); strings.Contains(body, "Cannot stop") {
		t.Errorf("got %s", body)
	}
}

func TestInterruption(t *testing.T) {
	s := newSite(t)
	const startPalworld, startWindrose = `hx-post="/games/palworld/start?page="`, `hx-post="/games/windrose/start?page="`
	const backup = `hx-post="/games/windrose/backup?page="`
	for _, tt := range []struct {
		state string
		want  []string
	}{
		{`"busy":false,"active":"palworld","operation":{"name":"update","game":"palworld"}`,
			[]string{"The update of Pal &amp; World was interrupted", startPalworld, "Keep Pal &amp; World running"}},
		{`"busy":false,"active":"palworld","operation":{"name":"start","game":"windrose"}`,
			[]string{"The start of Windrose was interrupted", startWindrose, "Start Windrose</button>", startPalworld}},
		{`"busy":false,"active":"","operation":{"name":"stop","game":"windrose"}`,
			[]string{"The stop of Windrose was interrupted", backup}},
		{`"busy":false,"active":"","operation":{"name":"stop","game":""}`,
			[]string{"The last operation was interrupted", "Choose the game"}},
		{`"busy":true,"active":"palworld","operation":{"name":"update","game":"palworld"}`,
			[]string{"Updating and restarting Pal &amp; World, started from the server"}},
		{`"busy":true,"active":"palworld","operation":{"id":"7","name":"start","game":"windrose","step":"backup","author":"Discord <Léa>"}`,
			[]string{"Starting Windrose…", "backing up", "Discord &lt;Léa&gt;", "/cancel?operation=7"}},
		{`"busy":true,"active":"palworld","operation":null`, []string{"Another operation is running, started from the server"}},
	} {
		s.daemon.state = tt.state
		_, body := s.do("GET", "/live", nil, nil)
		for _, want := range tt.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s: %q is missing from %s", tt.state, want, body)
			}
		}
		if strings.Contains(tt.state, `"busy":true`) == strings.Contains(body, "interrupted") {
			t.Errorf("%s: got %s", tt.state, body)
		}
	}
}

func TestSaves(t *testing.T) {
	s := newSite(t)
	for _, test := range []struct{ path, want string }{
		{"/games/palworld/saves/new?name=My+world+%232", "save new palworld My world #2"},
		{"/games/palworld/saves/0123abcd/use", "save use palworld 0123abcd"},
		{"/games/palworld/saves/0123abcd/delete", "save delete palworld 0123abcd --yes"},
		{"/games/palworld/saves/0123abcd/rename?name=+Coop+2+", "save rename palworld 0123abcd Coop 2"},
		{"/games/palworld/saves/default/restore?backup=20270101-050000.tar.gz", "restore palworld 20270101-050000.tar.gz --yes"},
	} {
		s.post(test.path, nil)
		waitOperation(t, s.app)
		if !s.called(test.want) {
			t.Errorf("%s: %q was not called", test.path, test.want)
		}
	}
	before := strings.Count(s.file("calls"), "\nrestore ")
	s.post("/games/palworld/saves/0123abcd/restore?backup=20270101-050000.tar.gz", nil)
	s.post("/games/palworld/saves/default/restore?backup=../../etc/passwd", nil)
	for _, form := range []string{"new", "0123abcd/rename"} {
		response, body := s.do("POST", "/games/palworld/saves/"+form+"?name=--yes", nil, map[string]string{"HX-Request": "true"})
		if response.Header.Get("HX-Retarget") != "find .form-error" || body != errLabel.Error() {
			t.Errorf("%s: the error is not in the form: %s", form, body)
		}
	}
	for _, action := range []string{"use", "delete", "rename?name=x"} {
		if body := s.post("/games/palworld/saves/--yes/"+action, nil); !strings.Contains(body, "does not exist any more") {
			t.Errorf("%s: got %s", action, body)
		}
	}
	if strings.Count(s.file("calls"), "\nrestore ") != before || strings.Contains(s.file("calls"), "palworld --yes") ||
		strings.Contains(s.file("calls"), "rename palworld 0123abcd --yes") {
		t.Error("an unsafe argument was accepted")
	}

	response, body := s.do("GET", "/games/palworld/saves/default/export", nil, nil)
	if body != "archive\n" || !strings.Contains(response.Header.Get("Content-Disposition"), "palworld-main-") {
		t.Errorf("got %q, %v", body, response.Header)
	}
	if response, _ := s.do("GET", "/games/palworld/saves/unknown/export", nil, nil); response.StatusCode != http.StatusNotFound {
		t.Errorf("unknown save: got %s", response.Status)
	}
	response, body = s.do("GET", "/games/palworld/saves/0123abcd/export", nil, nil)
	if response.StatusCode != http.StatusConflict || !strings.Contains(body, "is empty") {
		t.Errorf("got %s %s", response.Status, body)
	}
}

func upload(t *testing.T, name, filename, content string) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if name != "" {
		form.WriteField("name", name)
	}
	part, err := form.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(part, content)
	form.Close()
	return &body, form.FormDataContentType()
}

func TestUploads(t *testing.T) {
	s := newSite(t)
	send := func(path string, body io.Reader, kind string) string {
		_, answer := s.do("POST", path, body, map[string]string{"Content-Type": kind, "HX-Request": "true"})
		return answer
	}
	body, kind := upload(t, "friends", "save.tar.gz", "save content")
	send("/games/palworld/saves/import", body, kind)
	if !s.called("save import palworld friends") || s.file("import") != "save content" {
		t.Errorf("wrong save: %q", s.file("import"))
	}

	os.Remove(filepath.Join(s.dir, "import"))
	body, kind = upload(t, "cut", "cut.tar.gz", strings.Repeat("x", 10000))
	body.Truncate(5000)
	if answer := send("/games/palworld/saves/import", body, kind); !strings.Contains(answer, "could not be received") || s.file("import") != "" {
		t.Errorf("a truncated file was accepted: %s", answer)
	}
	if left, _ := filepath.Glob(filepath.Join(s.dir, ".upload-*")); len(left) > 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func TestCleanOutput(t *testing.T) {
	if got := cleanOutput("\x1b[1mPulling 1%\rPulling 99%\r\nDone"); got != "Pulling 99%\nDone" {
		t.Errorf("got %q", got)
	}
}

func TestGameFigures(t *testing.T) {
	s := newSite(t)
	s.app.metrics.Add(sampleAt(time.Now(), metrics.CPU, 42), nil, 8<<30)
	check := func(path string, want, unwanted []string) {
		t.Helper()
		_, body := s.do("GET", path, nil, nil)
		for _, text := range want {
			if !strings.Contains(body, text) {
				t.Errorf("%s: %q is missing from %s", path, text, body)
			}
		}
		for _, text := range unwanted {
			if strings.Contains(body, text) {
				t.Errorf("%s: %q should not be in %s", path, text, body)
			}
		}
	}
	// The game has not answered yet.
	check("/games/palworld/saves", []string{"<dd>–</dd>", "Uptime", "Last backup", "<small>main</small>", "Processor", "42%"}, nil)
	s.daemon.stats = `{"players":1,"max":4,"extra":[{"title":"World","value":"Day 12 <b>"}]}`
	check("/live?game=palworld", []string{"<dd>1 / 4</dd>", "Day 12 &lt;b&gt;"}, nil)
	check("/live?game=windrose", nil, []string{"<dt>Players", "Uptime", "Processor"})
	check("/live", []string{"Processor"}, []string{"<dt>"})

	s.app.forgetSaves()
	before := strings.Count(s.file("calls"), "save list palworld")
	check("/live?game=palworld", nil, nil)
	check("/live?game=palworld", nil, nil)
	if got := strings.Count(s.file("calls"), "save list palworld") - before; got != 1 {
		t.Errorf("the saves were read %d times", got)
	}
}

func TestSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Minute: "< 1 min", 5 * time.Minute: "5 min", 200 * time.Minute: "3 h 20 min", 52 * time.Hour: "2 d 4 h",
	} {
		if got := span(d); got != want {
			t.Errorf("%v: got %q, want %q", d, got, want)
		}
	}
}
