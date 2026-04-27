package telemetry

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestServerSenderNormalizesCollectionBaseURL(t *testing.T) {
	paths := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, rq *http.Request) {
		paths <- rq.URL.Path
		rw.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	sender := NewRequestServerSender(server.URL).(*RequestServerSender)
	if err := sender.UpsertInstallation(InstallationUpsert{InstallID: "install-1", EID: "eid"}); err != nil {
		t.Fatalf("UpsertInstallation() error = %v", err)
	}
	if err := sender.SendEvents(EventBatch{InstallID: "install-1", EID: "eid"}); err != nil {
		t.Fatalf("SendEvents() error = %v", err)
	}

	gotUpsert := <-paths
	gotEvents := <-paths

	if gotUpsert != "/roi-collect/install-1" {
		t.Fatalf("upsert path = %q, want %q", gotUpsert, "/roi-collect/install-1")
	}
	if gotEvents != "/roi-collect/install-1/events" {
		t.Fatalf("events path = %q, want %q", gotEvents, "/roi-collect/install-1/events")
	}
}
