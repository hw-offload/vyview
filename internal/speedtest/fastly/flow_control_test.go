package fastly

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/net/http2"
)

func TestTransportAdvertisesMultiGigabitReceiveCredit(t *testing.T) {
	for _, version := range []string{"auto", "2"} {
		t.Run(version, func(t *testing.T) {
			type credit struct {
				stream, connection uint32
				err                error
			}
			observed := make(chan credit, 1)
			server := httptest.NewUnstartedServer(nil)
			server.EnableHTTP2 = true
			server.Config.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){
				"h2": func(_ *http.Server, conn *tls.Conn, _ http.Handler) {
					got := credit{stream: 65535, connection: 65535}
					defer func() { observed <- got }()
					_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
					preface := make([]byte, len(http2.ClientPreface))
					if _, err := io.ReadFull(conn, preface); err != nil {
						got.err = err
						return
					}
					if string(preface) != http2.ClientPreface {
						got.err = fmt.Errorf("invalid HTTP/2 preface")
						return
					}
					framer := http2.NewFramer(conn, conn)
					if err := framer.WriteSettings(); err != nil {
						got.err = err
						return
					}
					for {
						frame, err := framer.ReadFrame()
						if err != nil {
							got.err = err
							return
						}
						switch frame := frame.(type) {
						case *http2.SettingsFrame:
							if window, ok := frame.Value(http2.SettingInitialWindowSize); ok {
								got.stream = window
							}
						case *http2.WindowUpdateFrame:
							if frame.StreamID == 0 {
								got.connection += frame.Increment
							}
						case *http2.HeadersFrame:
							// HPACK static-table entry 9 is ":status: 204".
							got.err = framer.WriteHeaders(http2.HeadersFrameParam{
								StreamID: frame.StreamID, EndStream: true, EndHeaders: true,
								BlockFragment: []byte{0x89},
							})
							return
						}
					}
				},
			}
			server.StartTLS()
			defer server.Close()

			cfg := defaultConfig()
			cfg.HTTPVersion = version
			rt, err := newTransport(cfg)
			if err != nil {
				t.Fatal(err)
			}
			transport := rt.(*http.Transport)
			transport.DialContext = (&net.Dialer{}).DialContext
			transport.TLSClientConfig.RootCAs = server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
			defer transport.CloseIdleConnections()
			cfg.BaseURL = server.URL
			cfg.Client = &http.Client{Transport: transport}
			client, err := newProtocolClient(cfg, "test")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := client.ping(context.Background()); err != nil {
				t.Fatal(err)
			}
			got := <-observed
			if got.err != nil {
				t.Fatal(got.err)
			}
			// A 10 Gbit/s path at 25 ms RTT needs 31.25 MB in flight.
			if got.stream < 31_250_000 {
				t.Fatalf("HTTP/2 stream credit = %d bytes: below the multi-gigabit bandwidth-delay product", got.stream)
			}
			if got.connection < got.stream {
				t.Fatalf("connection credit %d is smaller than stream credit %d", got.connection, got.stream)
			}
			if got.connection > 2*got.stream {
				t.Fatalf("connection credit %d exceeds the transfer and loaded-ping buffer budget", got.connection)
			}
		})
	}
}
