package caido_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	caido "github.com/caido-community/sdk-go"
	gen "github.com/caido-community/sdk-go/graphql"
)

// TestReplaySendFlowLive drives the 0.57 draft-then-start replay flow
// against a real Caido instance. It is skipped unless CAIDO_IT_URL is set
// (e.g. http://localhost:8457 for a docker `caido/caido:0.57.0` started
// with --allow-guests). The test logs in as guest, selects a project,
// seeds a session with a raw request, sends it, and asserts the response.
func TestReplaySendFlowLive(t *testing.T) {
	url := os.Getenv("CAIDO_IT_URL")
	if url == "" {
		t.Skip("set CAIDO_IT_URL to run live replay integration test")
	}

	// Target the test hits through Caido. Bind on all interfaces so the
	// dockerized Caido can reach it via host.docker.internal.
	target := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("hello-from-target"))
		},
	))
	defer target.Close()

	targetHost := os.Getenv("CAIDO_IT_TARGET_HOST")
	if targetHost == "" {
		targetHost = "host.docker.internal"
	}
	_, portStr, _ := strings.Cut(strings.TrimPrefix(target.URL, "http://"), ":")
	port, _ := strconv.Atoi(portStr)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	client, err := caido.NewClient(caido.Options{URL: url})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	token := guestLogin(t, client, ctx)
	client.SetAccessToken(token)
	selectAnyProject(t, client, ctx)

	conn := caido.ReplayConnection{Host: targetHost, Port: port, IsTLS: false}
	rawReq := "GET / HTTP/1.1\r\nHost: " + targetHost + ":" + portStr +
		"\r\nConnection: close\r\n\r\n"
	rawB64 := base64.StdEncoding.EncodeToString([]byte(rawReq))

	// Create a session seeded with the request (creates entry 1).
	sessionID, activeEntryID, err := client.Replay.CreateSession(
		ctx, &gen.CreateReplaySessionInput{
			RequestSource: caido.NewRawRequestSource(conn, rawB64),
		},
	)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if sessionID == "" || activeEntryID == "" {
		t.Fatalf("expected seeded session+entry, got session=%q entry=%q",
			sessionID, activeEntryID)
	}
	t.Logf("seeded session=%s activeEntry=%s", sessionID, activeEntryID)

	// Send via start task (sends the seeded draft).
	startResp, err := client.Replay.StartTask(ctx, sessionID)
	if err != nil {
		t.Fatalf("start task: %v", err)
	}
	if caido.IsTaskInProgress(startResp) {
		t.Fatalf("unexpected task-in-progress on fresh session")
	}

	sc, body := pollResponse(t, client, ctx, sessionID, activeEntryID)
	if sc != 200 {
		t.Fatalf("expected status 200, got %d", sc)
	}
	if !strings.Contains(body, "hello-from-target") {
		t.Fatalf("expected target body, got %q", body)
	}
	t.Logf("seeded-send OK: status=%d", sc)

	// Now exercise UpdateEntryDraft + StartTask on the existing session.
	sess, err := client.Replay.GetSession(ctx, sessionID)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if sess.ActiveEntryID == "" {
		t.Fatalf("expected active entry after first send")
	}
	rawReq2 := "GET /second HTTP/1.1\r\nHost: " + targetHost + ":" + portStr +
		"\r\nConnection: close\r\n\r\n"
	raw2B64 := base64.StdEncoding.EncodeToString([]byte(rawReq2))
	if err := client.Replay.UpdateEntryDraft(
		ctx, sess.ActiveEntryID, conn, raw2B64, nil,
	); err != nil {
		t.Fatalf("update draft: %v", err)
	}
	if _, err := client.Replay.StartTask(ctx, sessionID); err != nil {
		t.Fatalf("start task 2: %v", err)
	}
	sc2, body2 := pollResponse(t, client, ctx, sessionID, sess.ActiveEntryID)
	if sc2 != 200 || !strings.Contains(body2, "hello-from-target") {
		t.Fatalf("draft-send failed: status=%d body=%q", sc2, body2)
	}
	t.Logf("draft-send OK: status=%d", sc2)
}

func guestLogin(t *testing.T, c *caido.Client, ctx context.Context) string {
	t.Helper()
	resp, err := c.Auth.LoginAsGuest(ctx)
	if err != nil {
		t.Fatalf("login as guest: %v", err)
	}
	payload := resp.LoginAsGuest
	if payload.Token == nil {
		t.Fatalf("guest login returned no token (instance needs --allow-guests)")
	}
	return payload.Token.AccessToken
}

func selectAnyProject(t *testing.T, c *caido.Client, ctx context.Context) {
	t.Helper()
	resp, err := c.Projects.List(ctx)
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}
	if len(resp.Projects) == 0 {
		t.Skip("no project available on instance; create one first")
	}
	if _, err := c.Projects.Select(ctx, resp.Projects[0].Id); err != nil {
		t.Fatalf("select project: %v", err)
	}
	time.Sleep(2 * time.Second) // allow project DB to come up
}

func pollResponse(
	t *testing.T, c *caido.Client, ctx context.Context,
	sessionID, prevEntryID string,
) (int, string) {
	t.Helper()
	for range 30 {
		time.Sleep(400 * time.Millisecond)
		sess, err := c.Replay.GetSession(ctx, sessionID)
		if err != nil {
			t.Fatalf("poll get session: %v", err)
		}
		if sess.ActiveEntryID == "" || sess.ActiveEntryID == prevEntryID {
			continue
		}
		entry, err := c.Replay.GetEntry(
			ctx, sess.ActiveEntryID, gen.ReplaySessionKindHttp,
		)
		if err != nil {
			t.Fatalf("poll get entry: %v", err)
		}
		if entry == nil || entry.Request == nil || entry.Request.Response == nil {
			continue
		}
		decoded, _ := base64.StdEncoding.DecodeString(entry.Request.Response.Raw)
		return entry.Request.Response.StatusCode, string(decoded)
	}
	return 0, ""
}
