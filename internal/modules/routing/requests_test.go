package routing

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestEvents(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `{"payload":"internal warning"}`)
		fmt.Fprintln(w, `{"payload":"dns: exchanged A example.org"}`)
	}))
	defer server.Close()
	h := newAPIHandlers(&Manager{state: "running", clash: &ClashClient{baseURL: server.URL}})
	resp := httptest.NewRecorder()
	h.Requests(resp, httptest.NewRequest("GET", "/requests", nil))
	if data := resp.Body.String(); !strings.Contains(data, "example.org") || strings.Contains(data, "internal warning") {
		t.Fatal(data)
	}
}
