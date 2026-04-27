package telemetry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const DefaultCollectionBaseURL = "https://log.rainbond.com/roi-collect"

type RequestServerSender struct {
	baseURL    string
	httpClient *http.Client
}

func NewRequestServerSender(baseURL string) Sender {
	baseURL = normalizeCollectionBaseURL(baseURL)
	if baseURL == "" {
		return noopSender{}
	}

	return &RequestServerSender{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: 3 * time.Second,
		},
	}
}

func (s *RequestServerSender) UpsertInstallation(req InstallationUpsert) error {
	return s.doJSON(http.MethodPut, fmt.Sprintf("%s/%s", s.baseURL, url.PathEscape(req.InstallID)), req)
}

func (s *RequestServerSender) SendEvents(req EventBatch) error {
	return s.doJSON(http.MethodPost, fmt.Sprintf("%s/%s/events", s.baseURL, url.PathEscape(req.InstallID)), req)
}

func (s *RequestServerSender) doJSON(method, endpoint string, payload interface{}) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(method, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("request server %s %s returned %d: %s", method, endpoint, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return nil
}

func normalizeCollectionBaseURL(baseURL string) string {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		baseURL = DefaultCollectionBaseURL
	}

	parsed, err := url.Parse(baseURL)
	if err != nil {
		return strings.TrimRight(baseURL, "/")
	}

	cleanPath := path.Clean(parsed.Path)
	if cleanPath == "." || cleanPath == "/" || cleanPath == "" {
		cleanPath = "/roi-collect"
	}
	parsed.Path = cleanPath
	parsed.RawPath = ""
	return strings.TrimRight(parsed.String(), "/")
}
