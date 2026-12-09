package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/arthur-s/softpractice-cli/internal/learnercli"
)

func createLinkedLessonInDir(t *testing.T, root, workspaceID, projectID, assignmentID string, assignmentVersion int) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".softpractice"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := fmt.Sprintf(`{
  "schema_version": 2,
  "workspace_id": %q,
  "project_id": %q,
  "assignment_id": %q,
  "assignment_version": %d
}
`, workspaceID, projectID, assignmentID, assignmentVersion)
	if err := os.WriteFile(filepath.Join(root, ".softpractice", "project.json"), []byte(link), 0o600); err != nil {
		t.Fatal(err)
	}
	checks := `{
  "schema_version": 1,
  "checks": [{"name":"test check","executable":"git","args":["--version"],"timeout_seconds":30}]
}
`
	if err := os.WriteFile(filepath.Join(root, ".softpractice", "checks.json"), []byte(checks), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.py"), []byte("print('hello')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, arguments := range [][]string{
		{"init", "--quiet"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
	} {
		command := exec.Command("git", append([]string{"-C", root}, arguments...)...)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", arguments, err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte(".softpractice/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, arguments := range [][]string{
		{"add", "main.py"},
		{"add", "--force", ".softpractice/checks.json"},
		{"commit", "--quiet", "-m", "initial"},
	} {
		command := exec.Command("git", append([]string{"-C", root}, arguments...)...)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", arguments, err, output)
		}
	}
	canonical, err := canonicalProjectPath(root)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

type multiProjectTestFixture struct {
	workspaceID  string
	projectID    string
	assignmentID string
	title        string
}

func newMultiProjectAPI(t *testing.T, fixtures ...multiProjectTestFixture) *httptest.Server {
	t.Helper()
	byWorkspace := map[string]multiProjectTestFixture{}
	byAssignment := map[string]multiProjectTestFixture{}
	for _, item := range fixtures {
		byWorkspace[item.workspaceID] = item
		byAssignment[item.assignmentID] = item
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodPost && request.URL.Path == "/v1/auth/tokens/refresh":
			writeTestJSON(writer, map[string]any{
				"token_type": "Bearer", "access_token": "refreshed-access-token", "expires_in_seconds": 3600,
				"refresh_token": "refreshed-token", "refresh_idle_expires_at": time.Now().Add(time.Hour),
				"refresh_absolute_expires_at": time.Now().Add(2 * time.Hour),
			})
		case request.URL.Path == "/v1/me":
			writeTestJSON(writer, currentUser{ID: uuid.NewString(), Email: "learner@example.com", DisplayName: "Learner", EmailVerified: true})
		case strings.HasPrefix(request.URL.Path, "/v1/workspaces/") && strings.HasSuffix(request.URL.Path, "/current-assignment"):
			id := strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/v1/workspaces/"), "/current-assignment")
			item, ok := byWorkspace[id]
			if !ok {
				http.NotFound(writer, request)
				return
			}
			writeTestJSON(writer, map[string]any{
				"workspace": map[string]any{"id": item.workspaceID, "project_id": item.projectID, "state": "active"},
				"assignment": map[string]any{
					"id": item.assignmentID, "version": 1, "title": item.title, "state": "available",
					"local_checks": json.RawMessage(`{"schema_version":1,"checks":[{"name":"test check","executable":"git","args":["--version"],"timeout_seconds":30}]}`),
				},
			})
		case strings.HasPrefix(request.URL.Path, "/v1/assignments/") && !strings.HasSuffix(request.URL.Path, "/material"):
			assignmentID := strings.TrimPrefix(request.URL.Path, "/v1/assignments/")
			item, ok := byAssignment[assignmentID]
			if !ok {
				http.NotFound(writer, request)
				return
			}
			writeTestJSON(writer, assignmentDetail{
				ID: item.assignmentID, Version: 1, Title: item.title, Kind: "foundation",
				ProjectSetup: "download", ExerciseID: item.assignmentID, EstimatedMinutes: 30,
				InstructionsMarkdown: "Solve " + item.title, ContentSHA256: strings.Repeat("a", 64),
			})
		case strings.HasPrefix(request.URL.Path, "/v1/assignments/") && strings.HasSuffix(request.URL.Path, "/material"):
			assignmentID := strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/v1/assignments/"), "/material")
			writeTestJSON(writer, theoryMaterial{
				ID: assignmentID, Title: "Theory " + assignmentID, EstimatedMinutes: 10,
				Markdown: "Read theory for " + assignmentID,
			})
		case request.URL.Path == "/v1/submissions/"+currentSubmissionID+"/evaluation":
			writeTestJSON(writer, reviseEvaluationBody(currentSubmissionID))
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func connectMCPWithOptions(t *testing.T, ctx context.Context, client *learnercli.Client, serverOpts mcpServerOptions, clientOpts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	server, err := newMCPServer(ctx, client, serverOpts, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, clientOpts).
		Connect(ctx, clientTransport, &mcp.ClientSessionOptions{ProtocolVersion: mcpTestProtocols[0]})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = session.Close()
		_ = serverSession.Wait()
	})
	return session
}

func parseToolError(t *testing.T, result *mcp.CallToolResult) mcpToolError {
	t.Helper()
	if !result.IsError || len(result.Content) != 1 {
		t.Fatalf("result is not a tool error: %+v", result)
	}
	var payload struct {
		Error mcpToolError `json:"error"`
	}
	if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &payload); err != nil {
		t.Fatalf("tool error is not JSON: %v", err)
	}
	return payload.Error
}

func decodeToolPayload[T any](t *testing.T, result *mcp.CallToolResult) T {
	t.Helper()
	if result.IsError || len(result.Content) != 1 {
		t.Fatalf("unexpected tool result: %+v", result)
	}
	var payload T
	if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &payload); err != nil {
		t.Fatalf("decode tool payload: %v", err)
	}
	return payload
}

func hasProjectPath(items []mcpProjectSummary, want string) bool {
	for _, item := range items {
		if sameDirectory(item.Path, want) {
			return true
		}
	}
	return false
}

func TestMCPStdioInitializesWithoutProjectAndSupportsConnectAlias(t *testing.T) {
	for _, args := range [][]string{nil, {"connect"}} {
		name := "mcp"
		if len(args) > 0 {
			name = "mcp-connect-alias"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv(configDirectoryEnv, t.TempDir())
			t.Chdir(t.TempDir())
			input, writer := io.Pipe()
			output, outputWriter := io.Pipe()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			t.Cleanup(func() { _ = writer.Close(); _ = output.Close() })
			done := make(chan error, 1)
			go func() {
				done <- mcpCommand(ctx, nil, args, mcpServerOptions{}, input, outputWriter, io.Discard)
				_ = outputWriter.Close()
			}()
			scanner := bufio.NewScanner(output)
			send := func(line string) {
				t.Helper()
				if _, err := io.WriteString(writer, line+"\n"); err != nil {
					t.Fatal(err)
				}
			}
			read := func() map[string]any {
				t.Helper()
				if !scanner.Scan() {
					t.Fatalf("no JSON-RPC reply: %v", scanner.Err())
				}
				var value map[string]any
				if err := json.Unmarshal(scanner.Bytes(), &value); err != nil || value["jsonrpc"] != "2.0" {
					t.Fatalf("stdout: %s, %v", scanner.Text(), err)
				}
				return value
			}
			send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"claude-code","version":"1"}}}`)
			read()
			send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
			send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
			if tools := read()["result"].(map[string]any)["tools"].([]any); len(tools) != 10 {
				t.Fatalf("tools: %d", len(tools))
			}
			send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"status","arguments":{}}}`)
			failure := read()["result"].(map[string]any)
			if failure["isError"] != true || !strings.Contains(failure["content"].([]any)[0].(map[string]any)["text"].(string), "project_not_found") {
				t.Fatalf("empty workspace status: %+v", failure)
			}
			// Connection stays alive after project_not_found so the client shows no disconnect error.
			send(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"projects","arguments":{}}}`)
			listed := read()["result"].(map[string]any)
			if listed["isError"] == true {
				t.Fatalf("projects call failed: %+v", listed)
			}
			_ = writer.Close()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("stdio server did not exit when stdin closed")
			}
		})
	}
}

func TestMCPParentFolderSingleProjectAutoSelected(t *testing.T) {
	parent := t.TempDir()
	// Add unrelated and hidden directories alongside the single linked lesson project.
	if err := os.MkdirAll(filepath.Join(parent, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(parent, ".hidden-project", ".softpractice"), 0o700); err != nil {
		t.Fatal(err)
	}
	fixture := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "python-app-arch",
		assignmentID: "pa-foundation-01", title: "Pricing Rules",
	}
	lessonRoot := createLinkedLessonInDir(t, filepath.Join(parent, "python-app-arch"), fixture.workspaceID, fixture.projectID, fixture.assignmentID, 1)
	api := newMultiProjectAPI(t, fixture)

	ctx := withSettings(context.Background(), runtimeSettings{Language: languageEnglish, WebURL: "https://softpractice.example"})
	session := connectMCPWithOptions(t, ctx, savedTestClient(t, api.URL), mcpServerOptions{
		workDir: func() (string, error) { return parent, nil },
	}, nil)

	result, _ := callTool(t, session, "status", nil)
	statusPayload := decodeToolPayload[mcpStatus](t, result)
	if statusPayload.Assignment.ID != fixture.assignmentID || !sameDirectory(statusPayload.ProjectPath, lessonRoot) {
		t.Fatalf("auto-selected status = %+v", statusPayload)
	}
	result, body := callTool(t, session, "task", nil)
	if result.IsError || !strings.Contains(body, "Pricing Rules") {
		t.Fatalf("auto-selected task = %s", body)
	}
	// Static Markdown resources resolve the same auto-selected project.
	resource, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "softpractice://lesson/task"})
	if err != nil || len(resource.Contents) != 1 || !strings.Contains(resource.Contents[0].Text, "Pricing Rules") {
		t.Fatalf("task resource = %+v, %v", resource, err)
	}

	// Working inside a nested subdirectory of a linked project also resolves its root.
	nested := filepath.Join(lessonRoot, "src", "pkg")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	nestedSession := connectMCPWithOptions(t, ctx, savedTestClient(t, api.URL), mcpServerOptions{
		workDir: func() (string, error) { return nested, nil },
	}, nil)
	result, _ = callTool(t, nestedSession, "status", nil)
	nestedStatus := decodeToolPayload[mcpStatus](t, result)
	if !sameDirectory(nestedStatus.ProjectPath, lessonRoot) {
		t.Fatalf("nested cwd status = %+v", nestedStatus)
	}
}

func TestMCPParentFolderMultipleProjectsAndExplicitSelection(t *testing.T) {
	parent := t.TempDir()
	fixtureA := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "python-app-arch",
		assignmentID: "pa-foundation-01", title: "Pricing Rules",
	}
	fixtureB := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "clickhouse-analytics",
		assignmentID: "ch-analytics-01", title: "MergeTree Basics",
	}
	rootA := createLinkedLessonInDir(t, filepath.Join(parent, "python-app-arch"), fixtureA.workspaceID, fixtureA.projectID, fixtureA.assignmentID, 1)
	rootB := createLinkedLessonInDir(t, filepath.Join(parent, "clickhouse-analytics"), fixtureB.workspaceID, fixtureB.projectID, fixtureB.assignmentID, 1)
	api := newMultiProjectAPI(t, fixtureA, fixtureB)

	ctx := withSettings(context.Background(), runtimeSettings{Language: languageEnglish, WebURL: "https://softpractice.example"})
	session := connectMCPWithOptions(t, ctx, savedTestClient(t, api.URL), mcpServerOptions{
		workDir: func() (string, error) { return parent, nil },
	}, nil)

	// Calling without project returns project_ambiguous with both paths.
	result, _ := callTool(t, session, "status", nil)
	toolErr := parseToolError(t, result)
	if toolErr.Code != "project_ambiguous" || len(toolErr.Projects) != 2 {
		t.Fatalf("ambiguous error = %+v", toolErr)
	}

	// projects tool lists both locally without API calls.
	result, _ = callTool(t, session, "projects", nil)
	listed := decodeToolPayload[mcpProjectsOutput](t, result)
	if !hasProjectPath(listed.Projects, rootA) || !hasProjectPath(listed.Projects, rootB) {
		t.Fatalf("projects = %+v", listed.Projects)
	}

	// Relative subfolder name selects project A and propagates project into next_actions.
	result, _ = callTool(t, session, "status", map[string]any{"project": "python-app-arch"})
	statusA := decodeToolPayload[mcpStatus](t, result)
	if statusA.Assignment.ID != fixtureA.assignmentID || !sameDirectory(statusA.ProjectPath, rootA) ||
		len(statusA.NextActions) == 0 || statusA.NextActions[0].Arguments["project"] != "python-app-arch" {
		t.Fatalf("status A = %+v", statusA)
	}

	// Absolute path selects project B.
	result, body := callTool(t, session, "task", map[string]any{"project": rootB})
	if result.IsError || !strings.Contains(body, "MergeTree Basics") {
		t.Fatalf("task B = %s", body)
	}

	// Material with explicit lesson_id and result with explicit submission_id
	// work without selecting a project, while invalid project/submission_id fail cleanly.
	result, body = callTool(t, session, "material", map[string]any{"lesson_id": "ch-analytics-01"})
	if result.IsError || !strings.Contains(body, "Theory ch-analytics-01") {
		t.Fatalf("material by lesson_id = %s", body)
	}
	result, _ = callTool(t, session, "material", map[string]any{"lesson_id": "ch-analytics-01", "project": filepath.Join(parent, "missing")})
	if code := toolErrorCode(t, result); code != "project_not_found" {
		t.Fatalf("material with missing project = %q", code)
	}
	result, body = callTool(t, session, "result", map[string]any{"submission_id": currentSubmissionID})
	if result.IsError || !strings.Contains(body, "REVIEW-SUMMARY-TEXT") {
		t.Fatalf("result by submission_id = %s", body)
	}
	result, _ = callTool(t, session, "result", map[string]any{"submission_id": "not-a-uuid"})
	if code := toolErrorCode(t, result); code != "usage" {
		t.Fatalf("malformed submission_id = %q", code)
	}
}

func TestMCPRegistryFallbackForDesktopClients(t *testing.T) {
	configDir := t.TempDir()
	store := configStore{Path: filepath.Join(configDir, "config.json")}
	registry, ok := projectRegistryStoreFromConfig(store)
	if !ok {
		t.Fatal("expected registry store")
	}

	parent := t.TempDir()
	fixtureA := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "python-app-arch",
		assignmentID: "pa-foundation-01", title: "Pricing Rules",
	}
	fixtureB := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "clickhouse-analytics",
		assignmentID: "ch-analytics-01", title: "MergeTree Basics",
	}
	rootA := createLinkedLessonInDir(t, filepath.Join(parent, "dir-a"), fixtureA.workspaceID, fixtureA.projectID, fixtureA.assignmentID, 1)
	rootB := createLinkedLessonInDir(t, filepath.Join(parent, "dir-b"), fixtureB.workspaceID, fixtureB.projectID, fixtureB.assignmentID, 1)
	api := newMultiProjectAPI(t, fixtureA, fixtureB)
	if err := store.Save(cliConfig{APIURL: api.URL, WebURL: "https://softpractice.example", Language: "en"}); err != nil {
		t.Fatal(err)
	}

	emptyDesktopCWD := t.TempDir()
	ctx := withSettings(context.Background(), runtimeSettings{
		APIURL: api.URL, Language: languageEnglish, WebURL: "https://softpractice.example", Config: store,
	})
	session := connectMCPWithOptions(t, ctx, savedTestClient(t, api.URL), mcpServerOptions{
		workDir: func() (string, error) { return emptyDesktopCWD, nil },
	}, nil)

	// Record one project: Desktop auto-selects it without any manual server.
	if err := registry.Record(context.Background(), rootA); err != nil {
		t.Fatal(err)
	}
	result, body := callTool(t, session, "task", nil)
	if result.IsError || !strings.Contains(body, "Pricing Rules") {
		t.Fatalf("single registered project task = %s", body)
	}

	// Record a second project: omitting project asks to disambiguate, while project_id selects B.
	if err := registry.Record(context.Background(), rootB); err != nil {
		t.Fatal(err)
	}
	result, _ = callTool(t, session, "task", nil)
	if toolErr := parseToolError(t, result); toolErr.Code != "project_ambiguous" || len(toolErr.Projects) != 2 {
		t.Fatalf("two registered projects error = %+v", toolErr)
	}
	result, body = callTool(t, session, "task", map[string]any{"project": "clickhouse-analytics"})
	if result.IsError || !strings.Contains(body, "MergeTree Basics") {
		t.Fatalf("select by project_id = %s", body)
	}

	// Desktop can also scan a parent folder explicitly via projects(directory).
	result, _ = callTool(t, session, "projects", map[string]any{"directory": parent})
	listed := decodeToolPayload[mcpProjectsOutput](t, result)
	if !hasProjectPath(listed.Projects, rootA) || !hasProjectPath(listed.Projects, rootB) {
		t.Fatalf("projects(directory) = %+v", listed.Projects)
	}

	// Removing rootA from disk lets Desktop auto-select the remaining live project.
	if err := os.RemoveAll(rootA); err != nil {
		t.Fatal(err)
	}
	result, body = callTool(t, session, "task", nil)
	if result.IsError || !strings.Contains(body, "MergeTree Basics") {
		t.Fatalf("after deleting stale project = %s", body)
	}

	// Passing the parent folder explicitly as project auto-selects when 1 remains.
	result, body = callTool(t, session, "task", map[string]any{"project": parent})
	if result.IsError || !strings.Contains(body, "MergeTree Basics") {
		t.Fatalf("explicit parent dir with 1 project = %s", body)
	}
}

func TestMCPBareProjectIDDoesNotCollideWithCodeSubfolder(t *testing.T) {
	configDir := t.TempDir()
	store := configStore{Path: filepath.Join(configDir, "config.json")}
	registry, _ := projectRegistryStoreFromConfig(store)

	fixtureA := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "python-app-arch",
		assignmentID: "pa-foundation-01", title: "Pricing Rules",
	}
	fixtureB := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "clickhouse-analytics",
		assignmentID: "ch-analytics-01", title: "MergeTree Basics",
	}
	rootA := createLinkedLessonInDir(t, filepath.Join(t.TempDir(), "proj-a"), fixtureA.workspaceID, fixtureA.projectID, fixtureA.assignmentID, 1)
	// Ordinary code subfolder inside proj-a shares its name with proj-b's project_id.
	if err := os.MkdirAll(filepath.Join(rootA, "clickhouse-analytics"), 0o700); err != nil {
		t.Fatal(err)
	}
	rootB := createLinkedLessonInDir(t, filepath.Join(t.TempDir(), "proj-b"), fixtureB.workspaceID, fixtureB.projectID, fixtureB.assignmentID, 1)
	if err := registry.Record(context.Background(), rootB); err != nil {
		t.Fatal(err)
	}
	api := newMultiProjectAPI(t, fixtureA, fixtureB)
	if err := store.Save(cliConfig{APIURL: api.URL, WebURL: "https://softpractice.example", Language: "en"}); err != nil {
		t.Fatal(err)
	}

	ctx := withSettings(context.Background(), runtimeSettings{
		APIURL: api.URL, WebURL: "https://softpractice.example", Language: languageEnglish, Config: store,
	})
	session := connectMCPWithOptions(t, ctx, savedTestClient(t, api.URL), mcpServerOptions{
		workDir: func() (string, error) { return rootA, nil },
	}, nil)

	result, body := callTool(t, session, "task", map[string]any{"project": "clickhouse-analytics"})
	if result.IsError || !strings.Contains(body, "MergeTree Basics") {
		t.Fatalf("bare project_id collided with subfolder in cwd: %s", body)
	}
}

func TestMCPUnbornHeadInCWDDoesNotFallbackToOtherProject(t *testing.T) {
	configDir := t.TempDir()
	store := configStore{Path: filepath.Join(configDir, "config.json")}
	registry, _ := projectRegistryStoreFromConfig(store)

	// cwd is a linked project repo with an unborn HEAD (no commits yet).
	unbornDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(unbornDir, ".softpractice"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := fmt.Sprintf(`{"schema_version":2,"workspace_id":%q,"project_id":"broken-cwd","assignment_id":"b-01","assignment_version":1}`, uuid.NewString())
	if err := os.WriteFile(filepath.Join(unbornDir, ".softpractice", "project.json"), []byte(link), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", unbornDir, "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}

	// Another valid project sits in the registry; MCP must NOT silently target it.
	fixtureB := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "clickhouse-analytics",
		assignmentID: "ch-analytics-01", title: "MergeTree Basics",
	}
	rootB := createLinkedLessonInDir(t, filepath.Join(t.TempDir(), "proj-b"), fixtureB.workspaceID, fixtureB.projectID, fixtureB.assignmentID, 1)
	if err := registry.Record(context.Background(), rootB); err != nil {
		t.Fatal(err)
	}
	api := newMultiProjectAPI(t, fixtureB)
	if err := store.Save(cliConfig{APIURL: api.URL, WebURL: "https://softpractice.example", Language: "en"}); err != nil {
		t.Fatal(err)
	}

	ctx := withSettings(context.Background(), runtimeSettings{
		APIURL: api.URL, WebURL: "https://softpractice.example", Language: languageEnglish, Config: store,
	})
	session := connectMCPWithOptions(t, ctx, savedTestClient(t, api.URL), mcpServerOptions{
		workDir: func() (string, error) { return unbornDir, nil },
	}, nil)

	result, body := callTool(t, session, "task", nil)
	if !result.IsError || strings.Contains(body, "MergeTree Basics") || !strings.Contains(body, "no commit") {
		t.Fatalf("expected unborn HEAD error in cwd, not registry fallback: %s", body)
	}
}

func TestMCPSubmitExplicitProjectFromParentFolderAndConfirmationHardening(t *testing.T) {
	parent := t.TempDir()
	api := newMCPLessonAPI(t)
	rootA := createLinkedLessonInDir(t, filepath.Join(parent, "target-project"), api.workspaceID, "equipment-rental-python", "pa-foundation-01", 2)
	createLinkedLessonInDir(t, filepath.Join(parent, "other-project"), uuid.NewString(), "clickhouse-analytics", "ch-01", 1)

	var shown string
	ctx := withSettings(context.Background(), runtimeSettings{Language: languageEnglish, WebURL: "https://softpractice.example"})
	session := connectMCPWithOptions(t, ctx, savedTestClient(t, api.server.URL), mcpServerOptions{
		workDir: func() (string, error) { return parent, nil },
	}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, request *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			shown = request.Params.Message
			return &mcp.ElicitResult{Action: "accept"}, nil
		},
	})

	result, body := callTool(t, session, "submit", map[string]any{"project": "target-project"})
	if result.IsError || api.submissions.Load() != 1 {
		t.Fatalf("submit = %s (submissions=%d)", body, api.submissions.Load())
	}
	folderLine := ""
	for _, line := range strings.Split(shown, "\n") {
		if value, ok := strings.CutPrefix(line, "Folder: "); ok {
			folderLine = strings.TrimSpace(value)
			break
		}
	}
	if folderLine == "" || !sameDirectory(folderLine, rootA) {
		t.Fatalf("confirmation folder = %q, want %s (message=%q)", folderLine, rootA, shown)
	}
}

func TestMCPConfirmationRejectsNonceReplayAndLiveAPIURLSwitch(t *testing.T) {
	configDir := t.TempDir()
	store := configStore{Path: filepath.Join(configDir, "config.json")}
	api1 := newMCPLessonAPI(t)
	var api2Submissions int
	api2 := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodPost && request.URL.Path == "/v1/auth/tokens/refresh":
			writeTestJSON(writer, map[string]any{
				"token_type": "Bearer", "access_token": "refreshed-access-token", "expires_in_seconds": 3600,
				"refresh_token": "refreshed-token", "refresh_idle_expires_at": time.Now().Add(time.Hour),
				"refresh_absolute_expires_at": time.Now().Add(2 * time.Hour),
			})
		case request.URL.Path == "/v1/workspaces/"+api1.workspaceID+"/current-assignment":
			writeTestJSON(writer, map[string]any{
				"workspace":  map[string]any{"id": api1.workspaceID, "project_id": "equipment-rental-python", "state": "active"},
				"assignment": map[string]any{"id": "pa-foundation-01", "version": 2, "title": "Pricing", "state": "available"},
			})
		case request.Method == http.MethodPost && request.URL.Path == "/v1/workspaces/"+api1.workspaceID+"/assignments/pa-foundation-01/submissions":
			api2Submissions++
			writer.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer api2.Close()
	root := createPinnedLinkedGitRepository(t, api1.workspaceID, "pa-foundation-01", 2)

	if err := store.Save(cliConfig{APIURL: api1.server.URL, WebURL: "https://softpractice.example", Language: "en"}); err != nil {
		t.Fatal(err)
	}
	client := savedTestClient(t, api1.server.URL)
	ctx := withSettings(context.Background(), runtimeSettings{
		APIURL: api1.server.URL, WebURL: "https://softpractice.example", Language: languageEnglish, Config: store,
	})

	// Changing api_url during elicitation must be rejected specifically by
	// changed_since_confirmation even when api2 accepts the same workspace.
	switchedSession := connectMCPWithOptions(t, ctx, client, mcpServerOptions{
		pinnedProject: root,
	}, elicitationAnswer("accept", func() {
		_ = store.Save(cliConfig{APIURL: api2.URL, WebURL: "https://softpractice.example", Language: "en"})
		c2, _ := learnercli.NewClient(api2.URL, client.Store)
		_ = c2.SaveCredentials(learnercli.Credentials{
			APIURL: api2.URL, AccessToken: "access-token-2", AccessExpiresAt: time.Now().Add(time.Hour),
			RefreshToken: "refresh-token-2", RefreshIdleExpiresAt: time.Now().Add(time.Hour),
			RefreshAbsoluteExpiresAt: time.Now().Add(2 * time.Hour),
		})
	}))
	result, body := callTool(t, switchedSession, "submit", nil)
	if code := toolErrorCode(t, result); code != "changed_since_confirmation" {
		t.Fatalf("expected changed_since_confirmation after api_url switch, got %q: %s", code, body)
	}
	if api1.submissions.Load() != 0 || api2Submissions != 0 {
		t.Fatalf("submission leaked across api switch: api1=%d api2=%d", api1.submissions.Load(), api2Submissions)
	}

	// Single-use nonce cannot be replayed directly.
	srv := &mcpServer{stateKey: bytes.Repeat([]byte{1}, 32), pendingConfirms: map[string]time.Time{}}
	nonce, err := srv.issueConfirmationNonce()
	if err != nil || !srv.consumeConfirmationNonce(nonce) {
		t.Fatalf("first consume failed: %v", err)
	}
	if srv.consumeConfirmationNonce(nonce) {
		t.Fatal("replayed confirmation nonce was accepted twice")
	}
}

func TestMCPUpdateMismatchShowsLearnerInstructionsNotRestoreError(t *testing.T) {
	workspaceID := uuid.NewString()
	acceptedRoot := createLinkedLessonInDir(t, filepath.Join(t.TempDir(), "lesson"), workspaceID, "equipment-rental-python", "pa-foundation-01", 1)
	// Make an extra commit after the accepted revision so HEAD diverges.
	commitLearnerWork(t, acceptedRoot, "extra.py", "# extra work\n")

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/v1/workspaces/"+workspaceID+"/current-assignment":
			writeTestJSON(writer, map[string]any{
				"workspace": map[string]any{"id": workspaceID, "project_id": "equipment-rental-python", "state": "active"},
				"assignment": map[string]any{
					"id": "pa-foundation-02", "version": 1, "title": "Next lesson", "state": "available",
					"local_checks": json.RawMessage(`{"schema_version":1,"checks":[{"name":"test","executable":"git","args":["--version"],"timeout_seconds":30}]}`),
				},
			})
		case request.Method == http.MethodPost && request.URL.Path == "/v1/workspaces/"+workspaceID+"/current-assignment/course-update":
			writeTestJSON(writer, learnercli.CourseUpdate{
				Ref: "pa-foundation-01-to-02@1.0.0", FromAssignmentID: "pa-foundation-01", FromAssignmentVersion: 1,
				ToAssignmentID: "pa-foundation-02", ToAssignmentVersion: 1,
				BaseRevisionID: uuid.NewString(), BaseContentSHA256: strings.Repeat("0", 64),
				ArchiveSHA256: strings.Repeat("a", 64), ArchiveSize: 10,
			})
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	ctx := withSettings(context.Background(), runtimeSettings{Language: languageEnglish, WebURL: "https://softpractice.example"})
	session := connectMCPWithOptions(t, ctx, savedTestClient(t, server.URL), mcpServerOptions{
		workDir: func() (string, error) { return acceptedRoot, nil },
	}, elicitationAnswer("accept", nil))

	result, body := callTool(t, session, "update", nil)
	if !result.IsError || strings.Contains(body, "while the project was being restored") {
		t.Fatalf("MCP update reported bogus restore error: %s", body)
	}
	if !strings.Contains(body, "accepted") {
		t.Fatalf("expected learner mismatch guidance, got: %s", body)
	}
}

func TestMCPLiveAPIURLReloadWithoutRestart(t *testing.T) {
	configDir := t.TempDir()
	store := configStore{Path: filepath.Join(configDir, "config.json")}
	fixture := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "python-app-arch",
		assignmentID: "pa-foundation-01", title: "Reloaded API Title",
	}
	root := createLinkedLessonInDir(t, filepath.Join(t.TempDir(), "lesson"), fixture.workspaceID, fixture.projectID, fixture.assignmentID, 1)
	api1 := newMultiProjectAPI(t, multiProjectTestFixture{
		workspaceID: fixture.workspaceID, projectID: fixture.projectID,
		assignmentID: fixture.assignmentID, title: "Initial API Title",
	})
	api2 := newMultiProjectAPI(t, fixture)

	if err := store.Save(cliConfig{APIURL: api1.URL, WebURL: "https://softpractice.example", Language: "en"}); err != nil {
		t.Fatal(err)
	}
	client := savedTestClient(t, api1.URL)
	ctx := withSettings(context.Background(), runtimeSettings{
		APIURL: api1.URL, WebURL: "https://softpractice.example", Language: languageEnglish, Config: store,
	})
	session := connectMCPWithOptions(t, ctx, client, mcpServerOptions{
		workDir: func() (string, error) { return root, nil },
	}, nil)

	result, body := callTool(t, session, "task", nil)
	if result.IsError || !strings.Contains(body, "Initial API Title") {
		t.Fatalf("initial api task = %s", body)
	}

	// Simulate `softpractice set api-url <api2>` + `softpractice login` on the new URL.
	if err := store.Save(cliConfig{APIURL: api2.URL, WebURL: "https://softpractice.example", Language: "en"}); err != nil {
		t.Fatal(err)
	}
	api2Client, err := learnercli.NewClient(api2.URL, client.Store)
	if err != nil {
		t.Fatal(err)
	}
	if err := api2Client.SaveCredentials(learnercli.Credentials{
		APIURL: api2.URL, AccessToken: "access-token-2", AccessExpiresAt: time.Now().Add(time.Hour),
		RefreshToken: "refresh-token-2", RefreshIdleExpiresAt: time.Now().Add(time.Hour),
		RefreshAbsoluteExpiresAt: time.Now().Add(2 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	result, body = callTool(t, session, "task", nil)
	if result.IsError || !strings.Contains(body, "Reloaded API Title") {
		t.Fatalf("reloaded api task = %s", body)
	}
}

func TestCLIStatusRecordsProjectInRegistryEndToEnd(t *testing.T) {
	configDir := t.TempDir()
	store := configStore{Path: filepath.Join(configDir, "config.json")}
	fixture := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "python-app-arch",
		assignmentID: "pa-foundation-01", title: "Pricing Rules",
	}
	root := createLinkedLessonInDir(t, filepath.Join(t.TempDir(), "existing-v02-project"), fixture.workspaceID, fixture.projectID, fixture.assignmentID, 1)
	api := newMultiProjectAPI(t, fixture)

	ctx := withSettings(context.Background(), runtimeSettings{
		APIURL: api.URL, WebURL: "https://softpractice.example", Language: languageEnglish, Config: store,
	})
	var output, errOut bytes.Buffer
	if err := status(ctx, savedTestClient(t, api.URL), root, nil, &output, &errOut); err != nil {
		t.Fatalf("status: %v", err)
	}
	registry, ok := projectRegistryStoreFromConfig(store)
	if !ok {
		t.Fatal("expected registry store")
	}
	loaded, err := registry.Load(context.Background())
	if err != nil || len(loaded.Projects) != 1 || !sameDirectory(loaded.Projects[0].Path, root) {
		t.Fatalf("recorded registry after status = %+v, %v", loaded.Projects, err)
	}
}

func TestMCPPinnedProjectBlocksSwitchingAndProbing(t *testing.T) {
	parent := t.TempDir()
	fixtureA := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "python-app-arch",
		assignmentID: "pa-foundation-01", title: "Pricing Rules",
	}
	rootA := createLinkedLessonInDir(t, filepath.Join(parent, "a"), fixtureA.workspaceID, fixtureA.projectID, fixtureA.assignmentID, 1)
	api := newMultiProjectAPI(t, fixtureA)

	ctx := withSettings(context.Background(), runtimeSettings{Language: languageEnglish, WebURL: "https://softpractice.example"})
	session := connectMCPWithOptions(t, ctx, savedTestClient(t, api.URL), mcpServerOptions{
		pinnedProject: rootA,
		workDir:       func() (string, error) { return parent, nil },
	}, nil)

	// Same pinned project (omitted, explicit path, or project_id) works.
	result, body := callTool(t, session, "task", nil)
	if result.IsError || !strings.Contains(body, "Pricing Rules") {
		t.Fatalf("pinned default task = %s", body)
	}
	result, body = callTool(t, session, "task", map[string]any{"project": rootA})
	if result.IsError || !strings.Contains(body, "Pricing Rules") {
		t.Fatalf("pinned explicit same task = %s", body)
	}
	result, body = callTool(t, session, "task", map[string]any{"project": fixtureA.projectID})
	if result.IsError || !strings.Contains(body, "Pricing Rules") {
		t.Fatalf("pinned by project_id = %s", body)
	}

	// Passing the parent folder must be rejected even when rootA is its sole child (no sibling oracle).
	result, _ = callTool(t, session, "task", map[string]any{"project": parent})
	if code := toolErrorCode(t, result); code != "project_pinned" {
		t.Fatalf("pinned parent probe code = %q", code)
	}

	// Switching to a sibling project is rejected across task, material(lesson_id), and result(submission_id).
	rootB := createLinkedLessonInDir(t, filepath.Join(parent, "b"), uuid.NewString(), "clickhouse-analytics", "ch-01", 1)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"task", map[string]any{"project": rootB}},
		{"material", map[string]any{"lesson_id": "pa-foundation-01", "project": rootB}},
		{"result", map[string]any{"submission_id": currentSubmissionID, "project": rootB}},
	} {
		result, _ = callTool(t, session, tc.tool, tc.args)
		if code := toolErrorCode(t, result); code != "project_pinned" {
			t.Fatalf("%s pinned switch code = %q", tc.tool, code)
		}
	}

	// projects tool exposes only the pinned project.
	result, _ = callTool(t, session, "projects", map[string]any{"directory": parent})
	listed := decodeToolPayload[mcpProjectsOutput](t, result)
	if len(listed.Projects) != 1 || !hasProjectPath(listed.Projects, rootA) || hasProjectPath(listed.Projects, rootB) {
		t.Fatalf("pinned projects = %+v", listed.Projects)
	}
}

func TestMCPLiveConfigReloadRespectsFlagOverrides(t *testing.T) {
	// Keep system locale neutral on Windows CI where GetUserDefaultLocaleName returns en-US.
	previousLocale := systemLocaleNameFunc
	systemLocaleNameFunc = func() string { return "" }
	t.Cleanup(func() { systemLocaleNameFunc = previousLocale })

	configDir := t.TempDir()
	store := configStore{Path: filepath.Join(configDir, "config.json")}
	emptyDir := t.TempDir()

	// Without --lang flag, defaults to Russian and picks up config.json changes live.
	ctx := withSettings(context.Background(), runtimeSettings{Language: languageRussian, Config: store})
	session := connectMCPWithOptions(t, ctx, nil, mcpServerOptions{
		workDir: func() (string, error) { return emptyDir, nil },
	}, nil)

	result, _ := callTool(t, session, "status", nil)
	if errObj := parseToolError(t, result); !strings.Contains(errObj.Message, "Проект урока не найден") {
		t.Fatalf("expected Russian default message, got %q", errObj.Message)
	}
	if err := store.Save(cliConfig{Language: "en"}); err != nil {
		t.Fatal(err)
	}
	result, _ = callTool(t, session, "status", nil)
	if errObj := parseToolError(t, result); !strings.Contains(errObj.Message, "No linked lesson project") {
		t.Fatalf("expected live English reload, got %q", errObj.Message)
	}

	// Explicit --lang ru flag continues to win over config.json.
	pinnedLangSession := connectMCPWithOptions(t, ctx, nil, mcpServerOptions{
		languageFlag: languageRussian,
		workDir:      func() (string, error) { return emptyDir, nil },
	}, nil)
	result, _ = callTool(t, pinnedLangSession, "status", nil)
	if errObj := parseToolError(t, result); !strings.Contains(errObj.Message, "Проект урока не найден") {
		t.Fatalf("expected --lang ru override, got %q", errObj.Message)
	}
}

func TestMCPConcurrentCallsAndRegistryWrites(t *testing.T) {
	configDir := t.TempDir()
	store := configStore{Path: filepath.Join(configDir, "config.json")}
	registry, _ := projectRegistryStoreFromConfig(store)

	fixture := multiProjectTestFixture{
		workspaceID: uuid.NewString(), projectID: "python-app-arch",
		assignmentID: "pa-foundation-01", title: "Pricing Rules",
	}
	parent := t.TempDir()
	root := createLinkedLessonInDir(t, filepath.Join(parent, "lesson"), fixture.workspaceID, fixture.projectID, fixture.assignmentID, 1)
	api := newMultiProjectAPI(t, fixture)
	if err := store.Save(cliConfig{APIURL: api.URL, WebURL: "https://softpractice.example", Language: "en"}); err != nil {
		t.Fatal(err)
	}

	// Concurrent registry writes preserve every distinct project.
	var wg sync.WaitGroup
	var dirs []string
	for i := range 6 {
		dir := filepath.Join(parent, fmt.Sprintf("extra-%d", i))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
	}
	for _, dir := range dirs {
		wg.Go(func() {
			if err := registry.Record(context.Background(), dir); err != nil {
				t.Errorf("concurrent Record(%s): %v", dir, err)
			}
		})
	}
	wg.Wait()
	loaded, err := registry.Load(context.Background())
	if err != nil || len(loaded.Projects) != len(dirs) {
		t.Fatalf("concurrent registry = %d entries (%+v), err=%v", len(loaded.Projects), loaded.Projects, err)
	}

	// Concurrent MCP tool calls on the same server are race-free.
	ctx := withSettings(context.Background(), runtimeSettings{
		APIURL: api.URL, WebURL: "https://softpractice.example", Language: languageEnglish, Config: store,
	})
	session := connectMCPWithOptions(t, ctx, savedTestClient(t, api.URL), mcpServerOptions{
		workDir: func() (string, error) { return root, nil },
	}, nil)
	for range 6 {
		wg.Go(func() {
			if res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "projects", Arguments: map[string]any{}}); err != nil || res.IsError {
				t.Errorf("concurrent projects: %+v, %v", res, err)
			}
			if res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "task", Arguments: map[string]any{}}); err != nil || res.IsError {
				t.Errorf("concurrent task: %+v, %v", res, err)
			}
		})
	}
	wg.Wait()
}

func TestProjectRegistryPersistenceDeduplicationAndSymlinkSafety(t *testing.T) {
	dir := t.TempDir()
	store := projectRegistryStore{Path: filepath.Join(dir, "projects.json")}

	p1 := filepath.Join(dir, "one")
	p2 := filepath.Join(dir, "two")
	if err := os.MkdirAll(p1, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p2, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.Record(context.Background(), p1); err != nil {
		t.Fatal(err)
	}
	if err := store.Record(context.Background(), p2); err != nil {
		t.Fatal(err)
	}
	if err := store.Record(context.Background(), p1); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c1, _ := canonicalProjectPath(p1)
	c2, _ := canonicalProjectPath(p2)
	if len(loaded.Projects) != 2 || !sameDirectory(loaded.Projects[0].Path, c1) || !sameDirectory(loaded.Projects[1].Path, c2) {
		t.Fatalf("registry = %+v, want [%s, %s]", loaded.Projects, c1, c2)
	}

	// Corrupted regular file is repaired cleanly on next Record.
	if err := os.WriteFile(store.Path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Record(context.Background(), p2); err != nil {
		t.Fatalf("repair record: %v", err)
	}
	loaded, err = store.Load(context.Background())
	if err != nil || len(loaded.Projects) != 1 || !sameDirectory(loaded.Projects[0].Path, c2) {
		t.Fatalf("repaired registry = %+v, %v", loaded, err)
	}

	// Refuse symlinks and never wipe unreadable files on Unix.
	if runtime.GOOS != "windows" {
		target := filepath.Join(dir, "outside.json")
		if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		symlinkStore := projectRegistryStore{Path: filepath.Join(dir, "link-projects.json")}
		if err := os.Symlink(target, symlinkStore.Path); err != nil {
			t.Fatal(err)
		}
		if err := symlinkStore.Record(context.Background(), p1); err == nil {
			t.Fatal("expected symlink registry refusal")
		}
		data, _ := os.ReadFile(target)
		if string(data) != "keep" {
			t.Fatalf("symlink target modified: %q", data)
		}

		// Transient read error (e.g. EACCES) must not wipe the existing registry.
		if os.Geteuid() != 0 {
			originalBytes, _ := os.ReadFile(store.Path)
			if err := os.Chmod(store.Path, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(store.Path, 0o600) })
			if err := store.Record(context.Background(), p1); err == nil {
				t.Fatal("expected read error on unreadable registry")
			}
			if err := os.Chmod(store.Path, 0o600); err != nil {
				t.Fatal(err)
			}
			afterBytes, _ := os.ReadFile(store.Path)
			if !bytes.Equal(afterBytes, originalBytes) {
				t.Fatalf("unreadable registry was overwritten: %s", afterBytes)
			}
		}
	}
}

func TestMCPRejectsRemovedCommandsAndInvalidFlags(t *testing.T) {
	t.Setenv(configDirectoryEnv, t.TempDir())
	t.Setenv("SOFTPRACTICE_CREDENTIALS_DIR", t.TempDir())
	t.Setenv("SOFTPRACTICE_API_URL", "http://127.0.0.1:9")
	for _, args := range [][]string{
		{"mcp", "status"},
		{"mcp", "connect", "extra"},
		{"mcp", "--project", ""},
		{"mcp", "--project", "   "},
		{"mcp", "--stdio"},
		{"mcp", "--listen"},
		{"mcp", "setup", "claude-desktop", "--project", t.TempDir(), "--print"},
		{"mcp", "setup", "codex-desktop", "--project", t.TempDir(), "--print"},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			var output bytes.Buffer
			err := run(context.Background(), args, strings.NewReader(""), &output, io.Discard)
			if err == nil || output.Len() != 0 {
				t.Fatalf("%v: err=%v, stdout=%s", args, err, output.String())
			}
		})
	}
}
