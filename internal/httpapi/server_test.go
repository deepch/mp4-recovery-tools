package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestHealthz(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 1 << 20})
	res := get(srv, "/healthz")
	if res.Code != 200 || strings.TrimSpace(res.Body.String()) != "ok" {
		t.Fatalf("health %d %q", res.Code, res.Body.String())
	}
}

func TestMeta(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 99, AllowLocalPath: false})
	res := get(srv, "/v1/meta")
	if res.Code != 200 {
		t.Fatal(res.Code)
	}
	var body struct {
		Shell          string `json:"shell"`
		AllowLocalPath bool   `json:"allow_local_path"`
		MaxBytes       int64  `json:"max_bytes"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Shell != "server" || body.AllowLocalPath || body.MaxBytes != 99 {
		t.Fatalf("%#v", body)
	}
}

func TestMetaDesktopShell(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 99, AllowLocalPath: true, Shell: "desktop"})
	res := get(srv, "/v1/meta")
	if res.Code != 200 {
		t.Fatal(res.Code)
	}
	var body struct {
		Shell          string `json:"shell"`
		AllowLocalPath bool   `json:"allow_local_path"`
		MaxBytes       int64  `json:"max_bytes"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Shell != "desktop" || !body.AllowLocalPath || body.MaxBytes != 99 {
		t.Fatalf("%#v", body)
	}
}

func TestServeLoopbackShell(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 64, AllowLocalPath: true, Shell: "desktop"})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = srv.Serve(ln)
	}()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	res, err := http.Get("http://" + ln.Addr().String() + "/v1/meta")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		t.Fatalf("status %d %s", res.StatusCode, raw)
	}
	var body struct {
		Shell          string `json:"shell"`
		AllowLocalPath bool   `json:"allow_local_path"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body.Shell != "desktop" || !body.AllowLocalPath {
		t.Fatalf("%#v", body)
	}
}

func TestPostNotMP4(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 1 << 20})
	res := postFile(t, srv, "note.txt", []byte("hello"))
	if res.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status %d body %s", res.Code, res.Body.String())
	}
	if code := errCode(t, res); code != "not_mp4" {
		t.Fatalf("code %s", code)
	}
}

func TestLocalPathDisabled(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 1 << 20, AllowLocalPath: false})
	req := httptest.NewRequest(http.MethodPost, "/v1/jobs", strings.NewReader(`{"local_path":"/etc/passwd"}`))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest || errCode(t, res) != "local_path_disabled" {
		t.Fatalf("status %d body %s", res.Code, res.Body.String())
	}
}

func TestTooLarge(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 32})
	body := bytes.Repeat([]byte("x"), 200)
	req := httptest.NewRequest(http.MethodPost, "/v1/jobs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusRequestEntityTooLarge || errCode(t, res) != "too_large" {
		t.Fatalf("status %d body %s", res.Code, res.Body.String())
	}
}

func TestPage(t *testing.T) {
	root := moduleRoot(t)
	a, err := os.ReadFile(filepath.Join(root, "web", "ui", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "internal", "httpapi", "web", "ui", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("ui copies differ")
	}
	cssA, err := os.ReadFile(filepath.Join(root, "web", "ui", "styles.css"))
	if err != nil {
		t.Fatal(err)
	}
	cssB, err := os.ReadFile(filepath.Join(root, "internal", "httpapi", "web", "ui", "styles.css"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cssA, cssB) {
		t.Fatal("ui styles differ")
	}
	if !bytes.Contains(a, []byte("Browse")) || bytes.Contains(a, []byte("fully restored")) {
		t.Fatalf("page %s", a)
	}
	srv := newTest(t, Config{MaxBytes: 1 << 20})
	res := get(srv, "/")
	if res.Code != 200 || !bytes.Contains(res.Body.Bytes(), []byte("Browse")) {
		t.Fatalf("served %d %s", res.Code, res.Body.String())
	}
}

func TestServedPageBrowse(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 1 << 20})
	res := get(srv, "/")
	if res.Code != 200 {
		t.Fatalf("status %d", res.Code)
	}
	body := res.Body.String()
	if !strings.Contains(body, "Browse") {
		t.Fatal("served page has no Browse")
	}
	if strings.Contains(body, "fully restored") {
		t.Fatal("served page claims a full restore")
	}
	if !strings.Contains(body, "Saved in part") || !strings.Contains(body, "Saved") {
		t.Fatal("served page lost the result headings")
	}
	if !strings.Contains(body, `type="file"`) || !strings.Contains(body, "/output") {
		t.Fatal("server browse or save control is missing")
	}
	if !strings.Contains(body, "OpenFile") || !strings.Contains(body, "SaveFile") || !strings.Contains(body, "local_path") {
		t.Fatal("served page does not call the file dialogs")
	}
	if !strings.Contains(body, "/save") {
		t.Fatal("served page does not post the save")
	}
}

func TestServedPageStartsJob(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 1 << 20})
	res := get(srv, "/")
	if res.Code != 200 {
		t.Fatalf("status %d", res.Code)
	}
	body := res.Body.String()
	if !browseControl(body) {
		t.Fatal("served page has no control labeled Browse")
	}
	if !postsJobs(body) {
		t.Fatal("served page has no script or form that posts to /v1/jobs")
	}
	if strings.Contains(body, "fully restored") {
		t.Fatal("served page claims a full restore")
	}
}

func TestRepairBench(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 1 << 20})
	page := get(srv, "/")
	if page.Code != 200 {
		t.Fatalf("page %d", page.Code)
	}
	body := page.Body.String()
	cssRes := get(srv, "/styles.css")
	if cssRes.Code != 200 {
		t.Fatalf("css %d", cssRes.Code)
	}
	css := cssRes.Body.String()
	for _, color := range []string{"#101218", "#181b22", "#2c313c", "#eceae4", "#9a978f", "#f0c08a", "#3dbe8b", "#e08a45"} {
		if !strings.Contains(css, color) {
			t.Fatalf("stylesheet missing %s", color)
		}
	}
	for _, pale := range []string{"#f1f5f9", "#ffffff", "#f8fafc"} {
		if strings.Contains(strings.ToLower(css), pale) {
			t.Fatalf("stylesheet still uses pale %s", pale)
		}
	}
	if !strings.Contains(css, "monospace") {
		t.Fatal("box list is not monospace")
	}
	if !strings.Contains(css, ".box-off") || !strings.Contains(css, ".box-size") || !strings.Contains(css, "text-align: right") {
		t.Fatal("offset and size are not aligned right")
	}
	if !strings.Contains(css, "1fr 1fr") {
		t.Fatal("narrow layout does not wrap the figures")
	}
	if !strings.Contains(css, ".mark-saved") || !strings.Contains(css, ".mark-part") || !strings.Contains(css, ".mark-failed") {
		t.Fatal("saved, saved in part, and failure marks are missing")
	}
	if !strings.Contains(css, ".btn-primary") || !strings.Contains(css, "border-radius: 999px") {
		t.Fatal("download is not a pill")
	}
	if !strings.Contains(css, ".btn-quiet") {
		t.Fatal("another file is not a quiet outline")
	}
	sectionAt := strings.Index(body, "only-done")
	if sectionAt < 0 {
		t.Fatal("done section missing")
	}
	section := body[sectionAt:]
	bar := strings.Index(section, `id="file-bar"`)
	input := strings.Index(section, `id="done-input"`)
	kept := strings.Index(section, `id="done-kept"`)
	duration := strings.Index(section, `id="done-duration"`)
	dropped := strings.Index(section, `id="done-dropped"`)
	if bar < 0 || input < 0 || kept < 0 || duration < 0 || dropped < 0 || bar > input || input > kept || kept > duration || duration > dropped {
		t.Fatalf("result order bar=%d input=%d kept=%d duration=%d dropped=%d", bar, input, kept, duration, dropped)
	}
	if strings.Contains(section[:bar], "<canvas") {
		t.Fatal("a chart canvas comes before the container bar")
	}
	for _, piece := range []string{`id="download"`, "Download", `id="another"`, "Another file", "btn-primary", "btn-quiet"} {
		if !strings.Contains(section, piece) {
			t.Fatalf("done actions missing %s", piece)
		}
	}
	if !strings.Contains(body, "#d7d2c8") || !strings.Contains(body, "#7d8cff") || !strings.Contains(body, "#3d4658") {
		t.Fatal("container bar colors are missing")
	}
	if !strings.Contains(body, `+ " / " +`) {
		t.Fatal("track count is not kept / dropped")
	}
	if strings.Contains(body, "fully restored") {
		t.Fatal("served page claims a full restore")
	}
}

func TestJobSurvivesRequestEnd(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 1 << 20})
	seed, err := os.ReadFile(filepath.Join(moduleRoot(t), "testdata", "seed", "minimal.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	res := postFile(t, srv, "clip.mp4", seed)
	if res.Code != http.StatusAccepted {
		t.Fatalf("status %d %s", res.Code, res.Body.String())
	}
	var created struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Status != "queued" || !strings.HasPrefix(created.ID, "job_") {
		t.Fatalf("%#v", created)
	}
	deadline := time.Now().Add(15 * time.Second)
	var status string
	for time.Now().Before(deadline) {
		got := get(srv, "/v1/jobs/"+created.ID)
		if got.Code != 200 {
			t.Fatalf("get %d %s", got.Code, got.Body.String())
		}
		var body struct {
			Status string `json:"status"`
			Error  *struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		status = body.Status
		if status == "succeeded" {
			break
		}
		if status == "failed" {
			t.Fatalf("failed %#v", body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if status != "succeeded" {
		t.Fatalf("status %s", status)
	}
	listed := get(srv, "/v1/jobs/"+created.ID)
	var listedBody struct {
		Boxes []struct {
			Type   string `json:"type"`
			Offset int64  `json:"offset"`
			Size   int64  `json:"size"`
			Depth  int    `json:"depth"`
		} `json:"boxes"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &listedBody); err != nil {
		t.Fatal(err)
	}
	if len(listedBody.Boxes) < 2 {
		t.Fatalf("boxes %d", len(listedBody.Boxes))
	}
	var sawRoot, sawChild bool
	for _, box := range listedBody.Boxes {
		if box.Type == "" || box.Size <= 0 {
			t.Fatalf("%#v", box)
		}
		if box.Type == "ftyp" && box.Offset == 0 && box.Depth == 0 {
			sawRoot = true
		}
		if box.Depth > 0 {
			sawChild = true
		}
	}
	if !sawRoot || !sawChild {
		t.Fatalf("root %v child %v", sawRoot, sawChild)
	}
	out := get(srv, "/v1/jobs/"+created.ID+"/output")
	if out.Code != 200 {
		t.Fatalf("output %d %s", out.Code, out.Body.String())
	}
	if out.Header().Get("Content-Type") != "video/mp4" && !strings.Contains(out.Header().Get("Content-Type"), "video/mp4") {
		t.Fatalf("type %s", out.Header().Get("Content-Type"))
	}
	if !strings.Contains(out.Header().Get("Content-Disposition"), "clip.recovered.mp4") {
		t.Fatalf("disposition %s", out.Header().Get("Content-Disposition"))
	}
}

func newTest(t *testing.T, cfg Config) *Server {
	t.Helper()
	cfg.Dir = t.TempDir()
	if cfg.Workers == 0 {
		cfg.Workers = 1
	}
	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv
}

func get(srv *Server, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	return res
}

func postFile(t *testing.T, srv *Server, name string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/jobs", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	return res
}

func errCode(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Error.Code
}

var browseControlRE = regexp.MustCompile(`(?is)<(button|label)\b[^>]*>\s*Browse\b`)

func browseControl(html string) bool {
	return browseControlRE.MatchString(html)
}

func postsJobs(html string) bool {
	lower := strings.ToLower(html)
	if strings.Contains(lower, "<form") && strings.Contains(lower, `action="/v1/jobs"`) && strings.Contains(lower, "post") {
		return true
	}
	start := 0
	for {
		i := strings.Index(lower[start:], "<script")
		if i < 0 {
			return false
		}
		i += start
		j := strings.Index(lower[i:], "</script>")
		if j < 0 {
			return false
		}
		script := html[i : i+j]
		scriptLower := strings.ToLower(script)
		if strings.Contains(script, "/v1/jobs") && strings.Contains(scriptLower, "post") {
			return true
		}
		start = i + j + len("</script>")
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}
