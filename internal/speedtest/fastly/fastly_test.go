package fastly

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type mockService struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  []string
}

func newMockService(t *testing.T) *mockService {
	t.Helper()
	service := &mockService{}
	service.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		service.mu.Lock()
		service.calls = append(service.calls, request.Method+" "+request.URL.RequestURI())
		service.mu.Unlock()

		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Access-Control-Allow-Origin", "*")
		writer.Header().Set("Access-Control-Expose-Headers", "server-timing")
		writer.Header().Set("Timing-Allow-Origin", "*")
		writer.Header().Set("Server-Timing", "app;dur=0.010")

		switch request.URL.Path {
		case "/ping":
			if !allowMethods(writer, request, http.MethodGet, http.MethodHead) {
				return
			}
			writer.WriteHeader(http.StatusNoContent)
		case "/down":
			if !allowMethods(writer, request, http.MethodGet, http.MethodHead) {
				return
			}
			values, present := request.URL.Query()["bytes"]
			var size uint64
			if present {
				if len(values) != 1 || !decimalDigits(values[0]) {
					writer.WriteHeader(http.StatusBadRequest)
					return
				}
				parsed, err := strconv.ParseUint(values[0], 10, 64)
				if err != nil {
					writer.WriteHeader(http.StatusBadRequest)
					return
				}
				size = parsed
			}
			if size > 1<<30 {
				size = 1 << 30
			}
			writer.Header().Set("Content-Type", "application/octet-stream")
			writer.Header().Set("Content-Length", strconv.FormatUint(size, 10))
			if request.Method == http.MethodHead {
				writer.WriteHeader(http.StatusOK)
				return
			}
			writer.WriteHeader(http.StatusOK)
			chunk := bytes.Repeat([]byte{0x55}, 64<<10)
			remaining := size
			for remaining > 0 {
				count := uint64(len(chunk))
				if remaining < count {
					count = remaining
				}
				if _, err := writer.Write(chunk[:count]); err != nil {
					return
				}
				remaining -= count
			}
		case "/up":
			if !allowMethods(writer, request, http.MethodPost) {
				return
			}
			var count uint64
			buffer := make([]byte, 32<<10)
			for {
				read, err := request.Body.Read(buffer)
				for _, value := range buffer[:read] {
					if value != 0 {
						writer.WriteHeader(http.StatusBadRequest)
						return
					}
				}
				count += uint64(read)
				if err == io.EOF {
					break
				}
				if err != nil {
					return
				}
			}
			writer.Header().Set("Content-Type", "text/plain")
			writer.WriteHeader(http.StatusOK)
			fmt.Fprintf(writer, "%d", count)
		case "/meta":
			if !allowMethods(writer, request, http.MethodGet, http.MethodHead) {
				return
			}
			body := validMetadataJSON(t)
			writer.Header().Set("Content-Type", "application/json")
			writer.Header().Set("Content-Length", strconv.Itoa(len(body)))
			writer.WriteHeader(http.StatusOK)
			if request.Method == http.MethodGet {
				_, _ = writer.Write(body)
			}
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(service.server.Close)
	return service
}

func allowMethods(writer http.ResponseWriter, request *http.Request, methods ...string) bool {
	for _, method := range methods {
		if request.Method == method {
			return true
		}
	}
	writer.Header().Set("Allow", strings.Join(methods, ", "))
	writer.WriteHeader(http.StatusMethodNotAllowed)
	return false
}

func decimalDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func validMetadataJSON(t *testing.T) []byte {
	t.Helper()
	body, err := json.Marshal(MetaResponse{
		IP: "192.0.2.10", ASN: 64500, Org: "Example ISP", City: "Testville", Country: "TC",
		Coordinates: &Coordinates{Latitude: 12.5, Longitude: -45.25},
		POP:         POP{Code: "SYN", Name: "Synthetic POP", Group: "synthetic", Coordinates: &Coordinates{Latitude: 1, Longitude: 2}},
		Protocol:    "HTTP/1.1", Version: "service-7", Cargo: UpstreamRelease, Store: "/private/store/path",
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func serviceConfig(service *mockService) Config {
	cfg := defaultConfig()
	cfg.BaseURL = service.server.URL
	cfg.AllowHTTP = true
	cfg.Client = service.server.Client()
	cfg.Progress = "off"
	return cfg
}

func smallServiceConfig(service *mockService) Config {
	cfg := serviceConfig(service)
	one := 1
	cfg.Iterations = &one
	cfg.LatencySamples = 2
	cfg.MaxPayloadSize = 100_000
	derivePlans(&cfg, false, false)
	cfg.MaxTotalBytes = plannedBytes(cfg.Download) + plannedBytes(cfg.Upload) + failureBytePadding
	return cfg
}

func testProtocolClient(service *mockService) *protocolClient {
	client, err := newProtocolClient(serviceConfig(service), "test")
	if err != nil {
		panic(err)
	}
	return client
}

func (s *mockService) callSnapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}
