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

	"github.com/dop251/goja"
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
	repairAt := strings.Index(section, `id="repair"`)
	tabAt := strings.Index(section, `class="tabbar"`)
	fileAt := strings.Index(section, `class="sheet sheet-file"`)
	problemsAt := strings.Index(section, `class="sheet sheet-problems"`)
	structureAt := strings.Index(section, `class="sheet sheet-structure"`)
	if repairAt < 0 || tabAt < 0 || repairAt > tabAt {
		t.Fatal("repair is not outside the tabs")
	}
	if fileAt < 0 || problemsAt < 0 || structureAt < 0 || fileAt > problemsAt || problemsAt > structureAt {
		t.Fatal("tabs are not file, problems, structure")
	}
	fileSheet := section[fileAt:problemsAt]
	problemSheet := section[problemsAt:structureAt]
	structureSheet := section[structureAt:]
	for _, id := range []string{`id="done-input"`, `id="done-kept"`, `id="done-duration"`, "Input bytes", "Bytes kept", "Duration"} {
		if !strings.Contains(fileSheet, id) {
			t.Fatalf("file tab missing %s", id)
		}
	}
	if !strings.Contains(body, "Samples kept") || !strings.Contains(body, "Timescale") {
		t.Fatal("file tab does not show samples kept and timescale")
	}
	if strings.Contains(fileSheet, "samples_dropped") || strings.Contains(fileSheet, `id="file-bar"`) {
		t.Fatal("file tab shows dropped samples or the container bar")
	}
	for _, piece := range []string{`id="warning-list"`, `id="drop-list"`, "Code", "Offset", "Detail", "Dropped", "This fills in after repair."} {
		if !strings.Contains(problemSheet, piece) {
			t.Fatalf("problems tab missing %s", piece)
		}
	}
	bar := strings.Index(structureSheet, `id="file-bar"`)
	if bar < 0 || strings.Contains(structureSheet[:bar], "<canvas") {
		t.Fatal("structure tab is missing the container bar")
	}
	for _, id := range []string{`id="bar-legend"`, `id="box-scroll"`, `id="box-host"`, "This fills in after repair."} {
		if !strings.Contains(structureSheet, id) {
			t.Fatalf("structure tab missing %s", id)
		}
	}
	for _, piece := range []string{`id="download"`, "Download", `id="another"`, "Another file", "btn-primary", "btn-quiet"} {
		if !strings.Contains(section, piece) {
			t.Fatalf("done actions missing %s", piece)
		}
	}
	downloadTag := openTagWithID(section, "download")
	if !strings.Contains(downloadTag, "btn-primary") {
		t.Fatal("download is not the primary action")
	}
	anotherTag := openTagWithID(section, "another")
	if !strings.Contains(anotherTag, "btn-quiet") || strings.Contains(anotherTag, "btn-primary") {
		t.Fatal("another file is not quiet")
	}
	repairTag := openTagWithID(section, "repair")
	chosenActions := strings.Index(section, `class="actions when-chosen"`)
	doneActions := strings.Index(section, `class="actions when-done"`)
	if !strings.Contains(repairTag, "btn-primary") || chosenActions < 0 || doneActions < chosenActions || repairAt < chosenActions || repairAt > doneActions {
		t.Fatal("repair stays primary after a result")
	}
	if !strings.Contains(css, ".actions.when-chosen") || !strings.Contains(css, "body:has(#view-done:checked) .when-done") {
		t.Fatal("result actions stay visible before a result")
	}
	if !strings.Contains(body, "The playable part of the file.") {
		t.Fatal("headline missing")
	}
	if !strings.Contains(body, "No bytes were dropped, and there are no warnings.") {
		t.Fatal("clean result note missing")
	}
	if !strings.Contains(body, "No percentage") {
		t.Fatal("working state shows a percentage")
	}
	if !strings.Contains(body, "#d7d2c8") || !strings.Contains(body, "#7d8cff") || !strings.Contains(body, "#3d4658") {
		t.Fatal("container bar colors are missing")
	}
	if !strings.Contains(body, "samples_dropped") {
		t.Fatal("problems tab does not read dropped samples")
	}
	if !strings.Contains(body, "if (picked) chooseFile(picked);") {
		t.Fatal("choosing a file does not wait for repair")
	}
	if strings.Contains(body, "if (picked) start(") || strings.Contains(body, "if (chosen) start(") {
		t.Fatal("choosing a file starts the repair")
	}
	for _, banned := range []string{"fully restored", "frame width", "frame height", "sample rate", "lossless"} {
		if strings.Contains(strings.ToLower(body), banned) {
			t.Fatalf("page contains %q", banned)
		}
	}
}

func TestProblemsTabOpensWhenSamplesDropped(t *testing.T) {
	srv := newTest(t, Config{MaxBytes: 1 << 20})
	page := get(srv, "/")
	if page.Code != 200 {
		t.Fatalf("page %d", page.Code)
	}
	body := page.Body.String()
	if strings.Contains(body, "fully restored") {
		t.Fatal("served page claims a full restore")
	}
	if !strings.Contains(body, "applyResultSheet(") {
		t.Fatal("result does not choose a tab")
	}
	root := moduleRoot(t)
	mapSrc, err := os.ReadFile(filepath.Join(root, "web", "ui", "map.js"))
	if err != nil {
		t.Fatal(err)
	}
	rules := scriptByID(t, body, "sheet-rules")
	vm := goja.New()
	prog := fakeBoxDOM + string(mapSrc) + `
var radios = {};
function Radio(id) {
  this.id = id;
  this.checked = false;
  this.hidden = false;
}
document.getElementById = function(id) {
  if (!radios[id]) radios[id] = new Radio(id);
  return radios[id];
};
var window = { BoxMap: BoxMap };
` + rules + `
function run(report) {
  applyResultSheet(report);
  return {
    file: document.getElementById("sheet-file").checked,
    problems: document.getElementById("sheet-problems").checked,
    structure: document.getElementById("sheet-structure").checked,
    mark: resultMark(report),
    note: showClearNote(report)
  };
}
var hiddenHost = new Element();
hiddenHost.hidden = false;
hiddenHost.clientHeight = 240;
hiddenHost.scrollTop = 0;
hiddenHost.getClientRects = function() { return []; };
var shownHost = new Element();
shownHost.hidden = false;
shownHost.clientHeight = 240;
shownHost.scrollTop = 0;
shownHost.getClientRects = function() { return [1]; };
var boxes = [];
for (var i = 0; i < 30; i++) boxes.push({ type: "free", offset: i, size: 8, depth: 0 });
var probe = {
  dropped: run({ tracks: [{ samples_dropped: 4, samples_kept: 1 }], warnings: [], truncated: false }),
  warned: run({ tracks: [{ samples_dropped: 0 }], warnings: [{ code: "resync", offset: 8, detail: "cut" }], truncated: false }),
  truncated: run({ tracks: [], warnings: [], truncated: true }),
  clean: run({ tracks: [{ samples_dropped: 0, samples_kept: 5 }], warnings: [], truncated: false, duration_estimated: true }),
  hiddenRows: paintRowsIfVisible(hiddenHost, new Element(), boxes),
  shownRows: paintRowsIfVisible(shownHost, new Element(), boxes)
};
var probeJSON = JSON.stringify(probe);
`
	if _, err := vm.RunString(prog); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Dropped struct {
			File, Problems, Structure bool
			Mark                      string
			Note                      bool
		}
		Warned struct {
			File, Problems, Structure bool
			Mark                      string
		}
		Truncated struct {
			Problems bool
			Mark     string
		}
		Clean struct {
			File, Problems bool
			Mark           string
			Note           bool
		}
		HiddenRows int
		ShownRows  int
	}
	if err := json.Unmarshal([]byte(vm.Get("probeJSON").String()), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Dropped.Problems || got.Dropped.File || got.Dropped.Structure || got.Dropped.Mark != "Saved in part" || got.Dropped.Note {
		t.Fatalf("dropped samples %#v", got.Dropped)
	}
	if !got.Warned.Problems || got.Warned.File || got.Warned.Mark != "Saved in part" {
		t.Fatalf("warning %#v", got.Warned)
	}
	if !got.Truncated.Problems || got.Truncated.Mark != "Saved in part" {
		t.Fatalf("truncated %#v", got.Truncated)
	}
	if !got.Clean.File || got.Clean.Problems || got.Clean.Mark != "Saved" || !got.Clean.Note {
		t.Fatalf("clean %#v", got.Clean)
	}
	if got.HiddenRows != 0 {
		t.Fatalf("drew %d box rows while the list was hidden", got.HiddenRows)
	}
	if got.ShownRows < 1 {
		t.Fatal("visible box list drew no rows")
	}
}

func openTagWithID(html, id string) string {
	needle := `id="` + id + `"`
	at := strings.Index(html, needle)
	if at < 0 {
		return ""
	}
	start := strings.LastIndex(html[:at], "<")
	end := strings.Index(html[at:], ">")
	if start < 0 || end < 0 {
		return ""
	}
	return html[start : at+end]
}

func scriptByID(t *testing.T, html, id string) string {
	t.Helper()
	re := regexp.MustCompile(`(?s)<script id="` + regexp.QuoteMeta(id) + `"[^>]*>(.*?)</script>`)
	m := re.FindStringSubmatch(html)
	if m == nil {
		t.Fatalf("script %s missing", id)
	}
	return m[1]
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
