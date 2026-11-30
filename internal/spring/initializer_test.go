package spring

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestInitializerMetadataAndGenerationRetry(t *testing.T) {
	var metadataCalls atomic.Int32
	var generateCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/":
			if request.Header.Get("Accept") != "application/vnd.initializr.v2.1+json" {
				t.Errorf("Accept = %q", request.Header.Get("Accept"))
			}
			metadataCalls.Add(1)
			writer.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(writer, initializerMetadataJSON())
		case "/starter.zip":
			call := generateCalls.Add(1)
			if err := request.ParseForm(); err != nil {
				t.Error(err)
			}
			if request.Form.Get("type") != "gradle-project" || request.Form.Get("packaging") != "war" {
				t.Errorf("generation form = %#v", request.Form)
			}
			if len(request.Form["dependencies"]) != 2 || request.Form.Get("javaVersion") != "21" {
				t.Errorf("generation dependencies/version = %#v", request.Form)
			}
			if call == 1 {
				writer.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			writer.Header().Set("Content-Type", "application/zip")
			_, _ = writer.Write(projectArchive(t, map[string]string{
				"demo/pom.xml": "<project/>",
				"demo/src/main/java/com/example/demo/App.java": "class App {}",
			}))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	client := testInitializer(server.URL)
	metadata, err := client.Metadata(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if metadata.BootVersion.Default != "3.5.0" || len(metadata.Dependencies()) != 2 {
		t.Fatalf("metadata = %#v", metadata)
	}
	request := ProjectRequest{
		Group: "com.example", Artifact: "demo", Name: "Demo", PackageName: "com.example.demo",
		JavaVersion: "21", BuildTool: "gradle", Packaging: "war", BootVersion: "3.5.0",
		Dependencies: []string{"web", "actuator"},
	}
	parent := t.TempDir()
	projectPath, err := client.CreateProject(context.Background(), request, parent)
	if err != nil {
		t.Fatal(err)
	}
	if projectPath != filepath.Join(parent, "demo") {
		t.Fatalf("project path = %q", projectPath)
	}
	if content, err := os.ReadFile(filepath.Join(projectPath, "pom.xml")); err != nil || string(content) != "<project/>" {
		t.Fatalf("pom.xml = %q, %v", content, err)
	}
	if _, err := os.Stat(filepath.Join(projectPath, "src", "main", "java", "com", "example", "demo", "App.java")); err != nil {
		t.Fatal(err)
	}
	if metadataCalls.Load() != 1 || generateCalls.Load() != 2 {
		t.Fatalf("metadata/generate calls = %d/%d", metadataCalls.Load(), generateCalls.Load())
	}
}

func TestInitializerDoesNotRetryClientErrors(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(writer, "invalid request")
	}))
	defer server.Close()
	_, err := testInitializer(server.URL).Metadata(context.Background())
	if err == nil || !strings.Contains(err.Error(), "invalid request") || calls.Load() != 1 {
		t.Fatalf("Metadata() error = %v, calls = %d", err, calls.Load())
	}
}

func TestInitializerStopsRetryOnCancellation(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		writer.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := testInitializer(server.URL).Metadata(ctx)
	if !errors.Is(err, context.Canceled) || calls.Load() != 0 {
		t.Fatalf("Metadata() error = %v, calls = %d", err, calls.Load())
	}
}

func TestCreateProjectRejectsNonemptyDestinationBeforeDownload(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		_, _ = writer.Write(projectArchive(t, map[string]string{"demo/pom.xml": "<project/>"}))
	}))
	defer server.Close()
	parent := t.TempDir()
	destination := filepath.Join(parent, "demo")
	if err := os.Mkdir(destination, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := testInitializer(server.URL).CreateProject(context.Background(), validProjectRequest(), parent)
	if err == nil || !strings.Contains(err.Error(), "not empty") || calls.Load() != 0 {
		t.Fatalf("CreateProject() error = %v, calls = %d", err, calls.Load())
	}
	if content, err := os.ReadFile(filepath.Join(destination, "keep.txt")); err != nil || string(content) != "keep" {
		t.Fatalf("existing file = %q, %v", content, err)
	}
}

func TestCreateProjectAllowsEmptyDestination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write(projectArchive(t, map[string]string{"demo/pom.xml": "<project/>"}))
	}))
	defer server.Close()
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	projectPath, err := testInitializer(server.URL).CreateProject(context.Background(), validProjectRequest(), parent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(projectPath, "pom.xml")); err != nil {
		t.Fatal(err)
	}
}

func TestExtractProjectRejectsUnsafeArchivePaths(t *testing.T) {
	for _, name := range []string{"../escape.txt", "/absolute.txt", `C:\escape.txt`, "demo/../../escape.txt"} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			archive := projectArchive(t, map[string]string{name: "bad", "demo/pom.xml": "<project/>"})
			if _, err := ExtractProject(context.Background(), archive, "demo", parent); err == nil || !strings.Contains(err.Error(), "unsafe path") {
				t.Fatalf("ExtractProject() error = %v", err)
			}
			if _, err := os.Stat(filepath.Join(parent, "escape.txt")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unsafe file escaped staging: %v", err)
			}
		})
	}
}

func TestExtractProjectRejectsSymlinksAndMissingBuildFile(t *testing.T) {
	parent := t.TempDir()
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	header := &zip.FileHeader{Name: "demo/link", Method: zip.Deflate}
	header.SetMode(os.ModeSymlink | 0o777)
	entry, _ := writer.CreateHeader(header)
	_, _ = io.WriteString(entry, "../outside")
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractProject(context.Background(), archive.Bytes(), "demo", parent); err == nil || !strings.Contains(err.Error(), "unsupported file") {
		t.Fatalf("symlink error = %v", err)
	}
	if _, err := ExtractProject(context.Background(), projectArchive(t, map[string]string{"demo/README.md": "readme"}), "demo", t.TempDir()); err == nil || !strings.Contains(err.Error(), "does not contain") {
		t.Fatalf("missing build file error = %v", err)
	}
}

func TestProjectRequestValidation(t *testing.T) {
	valid := validProjectRequest()
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*ProjectRequest){
		func(request *ProjectRequest) { request.Group = "../bad" },
		func(request *ProjectRequest) { request.Artifact = "../bad" },
		func(request *ProjectRequest) { request.PackageName = "com.example.bad-name" },
		func(request *ProjectRequest) { request.BuildTool = "sbt" },
		func(request *ProjectRequest) { request.Packaging = "ear" },
		func(request *ProjectRequest) { request.Dependencies = []string{"../web"} },
	} {
		request := valid
		mutate(&request)
		if err := request.Validate(); err == nil {
			t.Fatalf("invalid request was accepted: %#v", request)
		}
	}
}

func TestInitializerRejectsMalformedMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, `{"bootVersion":{"values":[]}}`)
	}))
	defer server.Close()
	if _, err := testInitializer(server.URL).Metadata(context.Background()); err == nil {
		t.Fatal("incomplete metadata was accepted")
	}
}

func TestInitializerMetadataMatchesPublicJSON(t *testing.T) {
	var metadata InitializerMetadata
	if err := json.Unmarshal([]byte(initializerMetadataJSON()), &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata.Dependencies()) != 2 || metadata.Dependencies()[0].Description != "Web: Web dependency" {
		t.Fatalf("dependencies = %#v", metadata.Dependencies())
	}
}

func testInitializer(baseURL string) *Initializer {
	client := NewInitializer()
	client.BaseURL = baseURL
	client.RetryDelay = 0
	return client
}

func validProjectRequest() ProjectRequest {
	return ProjectRequest{
		Group: "com.example", Artifact: "demo", Name: "Demo", PackageName: "com.example.demo",
		JavaVersion: "17", BuildTool: "maven", Packaging: "jar", BootVersion: "3.5.0",
		Dependencies: []string{"web"},
	}
}

func initializerMetadataJSON() string {
	return `{
		"bootVersion":{"default":"3.5.0","values":[{"id":"3.5.0","name":"3.5.0"}]},
		"javaVersion":{"default":"17","values":[{"id":"17","name":"17"},{"id":"21","name":"21"}]},
		"type":{"default":"maven-project","values":[{"id":"maven-project","name":"Maven"}]},
		"packaging":{"default":"jar","values":[{"id":"jar","name":"Jar"},{"id":"war","name":"War"}]},
		"language":{"default":"java","values":[{"id":"java","name":"Java"}]},
		"dependencies":{"values":[{"name":"Web","values":[{"id":"web","name":"Spring Web","description":"Web dependency"}]},{"name":"Ops","values":[{"id":"actuator","name":"Actuator"}]}]}
	}`
}

func projectArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
