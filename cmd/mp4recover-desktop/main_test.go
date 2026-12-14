//go:build desktop

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestListenReportsDesktop(t *testing.T) {
	base, stop, err := listen()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)

	res, err := http.Get(base + "/v1/meta")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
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

	req, err := http.NewRequest(http.MethodPost, base+"/v1/jobs", strings.NewReader(`{"local_path":"/no/such/file"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	posted, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer posted.Body.Close()
	raw, err = io.ReadAll(posted.Body)
	if err != nil {
		t.Fatal(err)
	}
	if posted.StatusCode != http.StatusBadRequest || !strings.Contains(string(raw), "local_path_invalid") {
		t.Fatalf("status %d %s", posted.StatusCode, raw)
	}
	if strings.Contains(string(raw), "local_path_disabled") {
		t.Fatalf("local path disabled: %s", raw)
	}
}
