//go:build integration

package kafka

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"time"

	"cocaine/messaging"
)

func testTransport(t *testing.T, brokers []string, group string) *Transport {
	t.Helper()
	tr, err := New(brokers, group, WithErrorHandler(func(err error) {
		t.Logf("transport %s: %v", group, err)
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := tr.Close(); err != nil {
			t.Errorf("close transport: %v", err)
		}
	})
	return tr
}

func suffix(t *testing.T) string {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

func subscribe(t *testing.T, ctx context.Context, tr *Transport, topics ...string) <-chan messaging.Event {
	t.Helper()
	events := make(chan messaging.Event, 32)
	if err := tr.Subscribe(ctx, topics, func(ctx context.Context, event messaging.Event) error {
		select {
		case events <- event:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}); err != nil {
		t.Fatal(err)
	}
	return events
}

func receive(t *testing.T, ctx context.Context, events <-chan messaging.Event) messaging.Event {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-ctx.Done():
		t.Fatal("timed out waiting for event:", ctx.Err())
		return messaging.Event{}
	}
}

func TestServiceRoutingOverNetwork(t *testing.T) {
	raw := os.Getenv("COCAINE_KAFKA_BROKERS")
	if raw == "" {
		t.Skip("COCAINE_KAFKA_BROKERS not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	id := suffix(t)
	brokers := strings.Split(raw, ",")
	a := testTransport(t, brokers, "network-a-"+id)
	b := testTransport(t, brokers, "network-b-"+id)
	observer := testTransport(t, brokers, "network-observer-"+id)
	topicA, topicB := "network.a."+id, "network.b."+id
	toA := subscribe(t, ctx, a, topicA)
	toB := subscribe(t, ctx, b, topicB)
	copyB := subscribe(t, ctx, observer, topicB)

	wantB := messaging.Event{ID: id + "-b", Topic: topicB, Publisher: "service-a", Payload: []byte("request")}
	wantA := messaging.Event{ID: id + "-a", Topic: topicA, Publisher: "service-b", Payload: []byte("response")}
	for _, entry := range []struct {
		pub *Transport
		ev  messaging.Event
	}{{a, wantB}, {b, wantA}} {
		if err := entry.pub.Publish(ctx, entry.ev); err != nil {
			t.Fatal(err)
		}
	}
	for _, check := range []struct {
		ch   <-chan messaging.Event
		want messaging.Event
	}{{toA, wantA}, {toB, wantB}, {copyB, wantB}} {
		got := receive(t, ctx, check.ch)
		if got.ID != check.want.ID || got.Topic != check.want.Topic ||
			got.Publisher != check.want.Publisher || !bytes.Equal(got.Payload, check.want.Payload) {
			t.Fatalf("got %+v, want %+v", got, check.want)
		}
	}
	select {
	case got := <-toA:
		t.Fatalf("unexpected event delivered to service a: %+v", got)
	case got := <-toB:
		t.Fatalf("unexpected event delivered to service b: %+v", got)
	case <-time.After(500 * time.Millisecond):
	}
}

func TestFileServerEventsOverNetwork(t *testing.T) {
	raw, base := os.Getenv("COCAINE_KAFKA_BROKERS"), os.Getenv("FILESERVER_URL")
	if raw == "" || base == "" {
		t.Skip("COCAINE_KAFKA_BROKERS and FILESERVER_URL are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tr := testTransport(t, strings.Split(raw, ","), "files-test-"+suffix(t))
	events := subscribe(t, ctx, tr, "file.uploaded", "file.deleted")
	client := &http.Client{Timeout: 10 * time.Second}
	waitForHTTP(t, ctx, client, base+"/files/all")

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "test.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("buffered file")); err != nil {
		t.Fatal(err)
	}
	headers := make(textproto.MIMEHeader)
	headers.Set("Content-Disposition", `form-data; name="metadata"`)
	headers.Set("Content-Type", "application/json")
	part, err = writer.CreatePart(headers)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, `{"description":"integration","fileType":"FILE","size":13}`); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request(t, ctx, client, "POST", base+"/files", writer.FormDataContentType(), &body, http.StatusCreated)
	uploaded := receive(t, ctx, events)
	assertFileEvent(t, uploaded, "file.uploaded", "")
	id := string(uploaded.Payload)
	request(t, ctx, client, "GET", base+"/files/"+id, "", nil, http.StatusOK)
	request(t, ctx, client, "DELETE", base+"/files/"+id, "", nil, http.StatusNoContent)
	assertFileEvent(t, receive(t, ctx, events), "file.deleted", id)
	request(t, ctx, client, "DELETE", base+"/files/"+id, "", nil, http.StatusNotFound)

	content := bytes.Repeat([]byte("a"), 2048)
	checksum := sha256.Sum256(content)
	init := fmt.Sprintf(`{"filename":"large.txt","size":%d,"sha256":"%x","description":"integration","fileType":"FILE"}`, len(content), checksum)
	response := request(t, ctx, client, "POST", base+"/files", "application/json", strings.NewReader(init), http.StatusCreated)
	var transfer struct {
		TransferID string `json:"transferId"`
	}
	if err := json.Unmarshal(response, &transfer); err != nil || transfer.TransferID == "" {
		t.Fatalf("bad transfer response %s: %v", response, err)
	}
	chunk, err := http.NewRequestWithContext(ctx, "PATCH", base+"/files/transfers/"+transfer.TransferID, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	chunk.Header.Set("Content-Type", "application/octet-stream")
	chunk.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(content)-1, len(content)))
	doRequest(t, client, chunk, http.StatusNoContent)
	complete := base + "/files/transfers/" + transfer.TransferID + "/complete"
	request(t, ctx, client, "POST", complete, "", nil, http.StatusOK)
	assertFileEvent(t, receive(t, ctx, events), "file.uploaded", transfer.TransferID)
	request(t, ctx, client, "POST", complete, "", nil, http.StatusOK)
	request(t, ctx, client, "DELETE", base+"/files/"+transfer.TransferID, "", nil, http.StatusNoContent)
	assertFileEvent(t, receive(t, ctx, events), "file.deleted", transfer.TransferID)
}

func assertFileEvent(t *testing.T, event messaging.Event, topic, id string) {
	t.Helper()
	if event.Topic != topic || event.Publisher != "fileserver" || event.ID == "" ||
		len(event.Payload) != 36 || (id != "" && string(event.Payload) != id) {
		t.Fatalf("unexpected file event: %+v", event)
	}
}

func waitForHTTP(t *testing.T, ctx context.Context, client *http.Client, url string) {
	t.Helper()
	for {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("FileServer did not become ready:", ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func request(t *testing.T, ctx context.Context, client *http.Client, method, url, contentType string, body io.Reader, status int) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return doRequest(t, client, req, status)
}

func doRequest(t *testing.T, client *http.Client, req *http.Request, status int) []byte {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != status {
		t.Fatalf("%s %s: status %d, want %d: %s", req.Method, req.URL, resp.StatusCode, status, body)
	}
	return body
}
