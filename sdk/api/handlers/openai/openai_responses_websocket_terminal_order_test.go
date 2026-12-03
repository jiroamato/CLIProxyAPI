package openai

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/gorilla/websocket"
)

// A terminal error that arrives while an earlier event is still being written
// must follow that event, not tear the socket down mid-write.
func TestResponsesWebsocketTerminalErrorWaitsForActiveDataWrite(t *testing.T) {
	serverErrCh := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, errUpgrade := responsesWebsocketUpgrader.Upgrade(w, r, nil)
		if errUpgrade != nil {
			serverErrCh <- errUpgrade
			return
		}
		writer := newResponsesWebsocketWriter(conn)

		// Holding writeMu models the forwarding loop writing response.created.
		writer.writeMu.Lock()
		closeDone := make(chan bool, 1)
		go func() {
			wrote, _ := writer.closeWithPayloadAndCloseFrame([]byte(issue8663OverloadWSFrame), websocket.CloseTryAgainLater, "overloaded")
			closeDone <- wrote
		}()
		// The close must wait for the data writer instead of closing the socket.
		select {
		case <-closeDone:
			writer.writeMu.Unlock()
			serverErrCh <- errors.New("terminal close did not wait for the active data write")
			return
		case <-time.After(100 * time.Millisecond):
		}
		errWrite := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created"}`))
		writer.writeMu.Unlock()
		if errWrite != nil {
			serverErrCh <- errWrite
			return
		}
		if wrote := <-closeDone; !wrote {
			serverErrCh <- errors.New("terminal error frame was not written")
			return
		}
		serverErrCh <- nil
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, resp, errDial := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if errDial != nil {
		t.Fatalf("dial websocket: %v", errDial)
	}
	defer func() { _ = conn.Close() }()

	wantTypes := []string{"response.created", wsEventTypeError}
	for _, wantType := range wantTypes {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, payload, errRead := conn.ReadMessage()
		if errRead != nil {
			t.Fatalf("read %s frame: %v", wantType, errRead)
		}
		if got := ojson.GetBytesNoCopy(payload, "type").String(); got != wantType {
			t.Fatalf("frame type = %q, want %q; payload=%s", got, wantType, payload)
		}
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, extra, errClose := conn.ReadMessage()
	var closeErr *websocket.CloseError
	if !errors.As(errClose, &closeErr) || closeErr.Code != websocket.CloseTryAgainLater {
		t.Fatalf("expected CloseTryAgainLater (1013) after error frame, got payload=%s err=%v", extra, errClose)
	}
	if errServer := <-serverErrCh; errServer != nil {
		t.Fatalf("server error: %v", errServer)
	}
}
