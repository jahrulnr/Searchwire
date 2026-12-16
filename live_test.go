package searchwire

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLiveSearch(t *testing.T) {
	if os.Getenv("SEARCHWIRE_LIVE") != "1" {
		t.Skip("set SEARCHWIRE_LIVE=1 to run live network smoke test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := New(Config{}).Search(ctx, "Go programming language")
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) == 0 {
		t.Fatal("expected at least one merged result")
	}
	validURL := false
	for _, result := range resp.Results {
		if strings.HasPrefix(result.URL, "http://") || strings.HasPrefix(result.URL, "https://") {
			validURL = true
			break
		}
	}
	if !validURL {
		t.Fatal("expected at least one http(s) result URL")
	}
	if len(resp.Errors) > 0 {
		for _, sourceErr := range resp.Errors {
			log.Printf("partial source failure: %s: %s", sourceErr.Source, sourceErr.Error)
		}
	}
}

func TestLiveFetchLLMsTxt(t *testing.T) {
	if os.Getenv("SEARCHWIRE_LIVE") != "1" {
		t.Skip("set SEARCHWIRE_LIVE=1 to run live network smoke test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	res, err := New(Config{}).FetchLLMsTxt(ctx, "https://developers.openai.com/llms.txt")
	if err != nil {
		t.Fatalf("live llms.txt fetch: %v", err)
	}
	if res.LLMsTxt == nil || res.LLMsTxt.Title == "" {
		t.Fatalf("expected parsed title, got %#v", res.LLMsTxt)
	}
	if len(res.LLMsTxt.Sections) == 0 {
		t.Fatal("expected at least one section")
	}
}

// TestLiveSearchMedia exercises the search_media tool against the live
// media provider APIs and writes each tool output document under
// SEARCHWIRE_EVIDENCE_DIR (default /tmp/searchwire-281/evidence/) as release
// evidence. "birdsong" returns no Commons VIDEO files, so the video run
// uses "timelapse".
func TestLiveSearchMedia(t *testing.T) {
	if os.Getenv("SEARCHWIRE_LIVE") != "1" {
		t.Skip("set SEARCHWIRE_LIVE=1 to run live network smoke test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var def ToolDef
	found := false
	for _, d := range New(Config{}).Tools() {
		if d.Name == ToolSearchMedia {
			def, found = d, true
			break
		}
	}
	if !found {
		t.Fatal("search_media tool not registered")
	}

	dir := os.Getenv("SEARCHWIRE_EVIDENCE_DIR")
	if dir == "" {
		dir = "/tmp/searchwire-281/evidence"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runs := []struct {
		file string
		args string
	}{
		{"image.json", `{"query":"sunset","kinds":["image"]}`},
		{"audio.json", `{"query":"birdsong","kinds":["audio"]}`},
		{"video.json", `{"query":"timelapse","kinds":["video"]}`},
	}
	for _, run := range runs {
		raw, err := def.Run(ctx, json.RawMessage(run.args))
		if err != nil {
			t.Fatalf("%s: %v", run.file, err)
		}
		if err := os.WriteFile(filepath.Join(dir, run.file), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		var out toolSearchMediaOutput
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s decode: %v", run.file, err)
		}
		for _, e := range out.Errors {
			log.Printf("%s partial source failure: %s: %s", run.file, e.Source, e.Error)
		}
		log.Printf("%s: %d results, %d errors, %d warnings", run.file, len(out.Results), len(out.Errors), len(out.Warnings))
	}
}
