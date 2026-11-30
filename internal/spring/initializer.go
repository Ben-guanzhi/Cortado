package spring

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	DefaultInitializrURL = "https://start.spring.io"
	maxArchiveSize       = 32 << 20
	maxExtractedSize     = 64 << 20
	maxArchiveFiles      = 2000
)

var (
	groupPattern      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)
	artifactPattern   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)
	packagePattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)
	dependencyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

type MetadataOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type MetadataSelection struct {
	Default string           `json:"default"`
	Values  []MetadataOption `json:"values"`
}

type DependencyGroup struct {
	Name   string           `json:"name"`
	Values []MetadataOption `json:"values"`
}

type InitializerMetadata struct {
	BootVersion      MetadataSelection `json:"bootVersion"`
	JavaVersion      MetadataSelection `json:"javaVersion"`
	Type             MetadataSelection `json:"type"`
	Packaging        MetadataSelection `json:"packaging"`
	Language         MetadataSelection `json:"language"`
	DependencyGroups struct {
		Values []DependencyGroup `json:"values"`
	} `json:"dependencies"`
}

func (m InitializerMetadata) Dependencies() []MetadataOption {
	var result []MetadataOption
	for _, group := range m.DependencyGroups.Values {
		for _, dependency := range group.Values {
			dependency.Description = strings.TrimSpace(group.Name + ": " + dependency.Description)
			result = append(result, dependency)
		}
	}
	return result
}

type ProjectRequest struct {
	Group        string
	Artifact     string
	Name         string
	PackageName  string
	JavaVersion  string
	BuildTool    string
	Packaging    string
	BootVersion  string
	Dependencies []string
}

func (r ProjectRequest) Validate() error {
	if !groupPattern.MatchString(r.Group) {
		return errors.New("group must be a dot-separated Java package name")
	}
	if !artifactPattern.MatchString(r.Artifact) {
		return errors.New("artifact must contain only letters, numbers, underscores and hyphens")
	}
	if strings.TrimSpace(r.Name) == "" || strings.ContainsAny(r.Name, "\r\n\x00") {
		return errors.New("project name is required")
	}
	if !packagePattern.MatchString(r.PackageName) {
		return errors.New("package name must be a valid Java package name")
	}
	if r.JavaVersion == "" || r.BootVersion == "" {
		return errors.New("Java and Spring Boot versions are required")
	}
	switch r.BuildTool {
	case "maven", "gradle":
	default:
		return errors.New("build tool must be maven or gradle")
	}
	if r.Packaging != "jar" && r.Packaging != "war" {
		return errors.New("packaging must be jar or war")
	}
	for _, dependency := range r.Dependencies {
		if !dependencyPattern.MatchString(dependency) {
			return fmt.Errorf("invalid dependency ID %q", dependency)
		}
	}
	return nil
}

type ProjectGenerator interface {
	Metadata(context.Context) (InitializerMetadata, error)
	CreateProject(context.Context, ProjectRequest, string) (string, error)
}

type Initializer struct {
	BaseURL    string
	HTTPClient *http.Client
	Retries    int
	RetryDelay time.Duration
}

func NewInitializer() *Initializer {
	return &Initializer{
		BaseURL:    DefaultInitializrURL,
		HTTPClient: &http.Client{Timeout: 20 * time.Second},
		Retries:    2,
		RetryDelay: 300 * time.Millisecond,
	}
}

func (c *Initializer) Metadata(ctx context.Context) (InitializerMetadata, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/"), nil)
	if err != nil {
		return InitializerMetadata{}, err
	}
	request.Header.Set("Accept", "application/vnd.initializr.v2.1+json")
	body, err := c.do(request)
	if err != nil {
		return InitializerMetadata{}, fmt.Errorf("load Spring Initializr metadata: %w", err)
	}
	var metadata InitializerMetadata
	if err := json.Unmarshal(body, &metadata); err != nil {
		return InitializerMetadata{}, fmt.Errorf("decode Spring Initializr metadata: %w", err)
	}
	if err := validateMetadata(metadata); err != nil {
		return InitializerMetadata{}, err
	}
	return metadata, nil
}

func validateMetadata(metadata InitializerMetadata) error {
	if len(metadata.BootVersion.Values) == 0 || len(metadata.JavaVersion.Values) == 0 {
		return errors.New("Spring Initializr returned incomplete version metadata")
	}
	if len(metadata.Packaging.Values) == 0 || len(metadata.Type.Values) == 0 {
		return errors.New("Spring Initializr returned incomplete project metadata")
	}
	return nil
}

func (c *Initializer) Generate(ctx context.Context, request ProjectRequest) ([]byte, error) {
	if err := request.Validate(); err != nil {
		return nil, err
	}
	buildType := "maven-project"
	if request.BuildTool == "gradle" {
		buildType = "gradle-project"
	}
	form := url.Values{
		"type":        {buildType},
		"language":    {"java"},
		"bootVersion": {request.BootVersion},
		"baseDir":     {request.Artifact},
		"groupId":     {request.Group},
		"artifactId":  {request.Artifact},
		"name":        {request.Name},
		"packageName": {request.PackageName},
		"javaVersion": {request.JavaVersion},
		"packaging":   {request.Packaging},
	}
	for _, dependency := range request.Dependencies {
		form.Add("dependencies", dependency)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/starter.zip", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	httpRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	archive, err := c.do(httpRequest)
	if err != nil {
		return nil, fmt.Errorf("generate Spring Boot project: %w", err)
	}
	return archive, nil
}

func (c *Initializer) CreateProject(ctx context.Context, request ProjectRequest, targetParent string) (string, error) {
	if err := request.Validate(); err != nil {
		return "", err
	}
	parent, err := filepath.Abs(targetParent)
	if err != nil {
		return "", fmt.Errorf("resolve target path: %w", err)
	}
	if err := ensureDestination(filepath.Join(parent, request.Artifact)); err != nil {
		return "", err
	}
	archive, err := c.Generate(ctx, request)
	if err != nil {
		return "", err
	}
	return ExtractProject(ctx, archive, request.Artifact, parent)
}

func (c *Initializer) do(request *http.Request) ([]byte, error) {
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	retries := c.Retries
	if retries < 0 {
		retries = 0
	}
	delay := c.RetryDelay
	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		attemptRequest := request.Clone(request.Context())
		if attempt > 0 && request.GetBody != nil {
			body, err := request.GetBody()
			if err != nil {
				return nil, err
			}
			attemptRequest.Body = body
		}
		body, retryable, err := c.doOnce(client, attemptRequest)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retryable || attempt == retries || request.Context().Err() != nil {
			break
		}
		timer := time.NewTimer(delay)
		select {
		case <-request.Context().Done():
			timer.Stop()
			return nil, request.Context().Err()
		case <-timer.C:
		}
		delay *= 2
	}
	return nil, lastErr
}

func (c *Initializer) doOnce(client *http.Client, request *http.Request) ([]byte, bool, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, true, err
	}
	defer response.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxArchiveSize+1))
	if readErr != nil {
		return nil, true, readErr
	}
	if len(body) > maxArchiveSize {
		return nil, false, fmt.Errorf("response exceeds %d MiB", maxArchiveSize>>20)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		retryable := response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500
		message := strings.TrimSpace(string(body))
		if message == "" {
			message = response.Status
		}
		return nil, retryable, fmt.Errorf("Spring Initializr returned %s: %s", response.Status, message)
	}
	return body, false, nil
}

func ExtractProject(ctx context.Context, archive []byte, artifact, targetParent string) (string, error) {
	if !artifactPattern.MatchString(artifact) {
		return "", errors.New("invalid artifact name")
	}
	parent, err := filepath.Abs(targetParent)
	if err != nil {
		return "", fmt.Errorf("resolve target path: %w", err)
	}
	destination := filepath.Join(parent, artifact)
	if err := ensureDestination(destination); err != nil {
		return "", err
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", fmt.Errorf("create target directory: %w", err)
	}
	staging, err := os.MkdirTemp(parent, ".cortado-initializr-")
	if err != nil {
		return "", fmt.Errorf("create staging directory: %w", err)
	}
	defer os.RemoveAll(staging)
	zipReader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return "", fmt.Errorf("read generated project archive: %w", err)
	}
	root, err := extractArchive(ctx, zipReader, staging)
	if err != nil {
		return "", err
	}
	if err := ensureDestination(destination); err != nil {
		return "", err
	}
	if err := os.Remove(destination); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("prepare empty target directory: %w", err)
	}
	if err := os.Rename(root, destination); err != nil {
		return "", fmt.Errorf("move generated project into place: %w", err)
	}
	return destination, nil
}

func ensureDestination(destination string) error {
	entries, err := os.ReadDir(destination)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect target directory: %w", err)
	}
	if len(entries) != 0 {
		return fmt.Errorf("target directory is not empty: %s", destination)
	}
	return nil
}

func extractArchive(ctx context.Context, archive *zip.Reader, staging string) (string, error) {
	var files []*zip.File
	var total int64
	for _, file := range archive.File {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if len(files) >= maxArchiveFiles {
			return "", errors.New("project archive contains too many files")
		}
		_, ok := archivePath(file.Name)
		if !ok {
			return "", fmt.Errorf("project archive contains unsafe path %q", file.Name)
		}
		if file.Mode()&os.ModeSymlink != 0 || (!file.FileInfo().IsDir() && !file.Mode().IsRegular()) {
			return "", fmt.Errorf("project archive contains unsupported file %q", file.Name)
		}
		if file.UncompressedSize64 > uint64(maxExtractedSize) || total+int64(file.UncompressedSize64) > maxExtractedSize {
			return "", errors.New("project archive exceeds the 64 MiB extraction limit")
		}
		total += int64(file.UncompressedSize64)
		files = append(files, file)
	}
	if len(files) == 0 {
		return "", errors.New("project archive is empty")
	}
	root := ""
	for _, file := range files {
		name, _ := archivePath(file.Name)
		first, _, found := strings.Cut(name, "/")
		if !found && root != "" && root != first {
			root = ""
			break
		}
		if root == "" {
			root = first
		} else if root != first {
			root = ""
			break
		}
	}
	written := false
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name, _ := archivePath(file.Name)
		if root != "" {
			if name == root {
				continue
			}
			name = strings.TrimPrefix(name, root+"/")
		}
		target := filepath.Join(staging, filepath.FromSlash(name))
		relative, err := filepath.Rel(staging, target)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("unsafe project archive path %q", file.Name)
		}
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return "", err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "", err
		}
		if err := extractFile(file, target); err != nil {
			return "", err
		}
		written = true
	}
	if !written {
		return "", errors.New("project archive contains no files")
	}
	for _, candidate := range []string{"pom.xml", "build.gradle", "build.gradle.kts"} {
		if info, err := os.Stat(filepath.Join(staging, candidate)); err == nil && info.Mode().IsRegular() {
			return staging, nil
		}
	}
	return "", errors.New("generated archive does not contain a Maven or Gradle project")
}

func archivePath(name string) (string, bool) {
	name = strings.ReplaceAll(name, "\\", "/")
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsRune(name, '\x00') || len(name) > 1 && name[1] == ':' {
		return "", false
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == ".." {
			return "", false
		}
	}
	name = strings.TrimPrefix(path.Clean("/"+name), "/")
	if name == "." || name == "" || path.IsAbs(name) {
		return "", false
	}
	return name, true
}

func extractFile(file *zip.File, target string) error {
	reader, err := file.Open()
	if err != nil {
		return fmt.Errorf("read archived file %q: %w", file.Name, err)
	}
	defer reader.Close()
	output, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("create project file %q: %w", file.Name, err)
	}
	written, copyErr := io.Copy(output, io.LimitReader(reader, maxExtractedSize+1))
	if copyErr == nil && written > maxExtractedSize {
		copyErr = errors.New("archived file exceeds the 64 MiB extraction limit")
	}
	closeErr := output.Close()
	if copyErr != nil {
		return fmt.Errorf("extract project file %q: %w", file.Name, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close project file %q: %w", file.Name, closeErr)
	}
	return nil
}
