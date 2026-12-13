package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/mihakralj/vyview/internal/auth"
	"github.com/mihakralj/vyview/internal/containers"
	"github.com/mihakralj/vyview/internal/demo"
	"github.com/mihakralj/vyview/internal/diag"
	"github.com/mihakralj/vyview/internal/live"
	"github.com/mihakralj/vyview/internal/metrics"
	"github.com/mihakralj/vyview/internal/probe"
	"github.com/mihakralj/vyview/internal/release"
	"github.com/mihakralj/vyview/internal/ring"
	"github.com/mihakralj/vyview/internal/speedtest"
	"github.com/mihakralj/vyview/internal/sse"
	"github.com/mihakralj/vyview/internal/storage"
	"github.com/mihakralj/vyview/internal/wan"
)

func main() {
	// A private flag set: linked M-Lab packages register -locate.url and
	// -anonymize.ip on flag.CommandLine during init.
	flags := flag.NewFlagSet("vyview", flag.ExitOnError)
	addr := flags.String("addr", "127.0.0.1:8080", "TCP listen address for the HTTP server (ignored when -unix is set)")
	unixSock := flags.String("unix", "", "UNIX domain socket path for reverse-proxy HTTP serving (e.g. /run/vyview-web/web.sock)")
	allowLAN := flags.Bool("allow-lan", false, "allow binding to non-loopback LAN/router addresses")
	mode := flags.String("mode", "demo", "run mode: demo (fixtures), live (web dashboard), probe (CAP_NET_ADMIN UNIX socket helper), or podman-export (Podman snapshot writer for the probe)")
	authMode := flags.String("auth", "vyos", "authentication mode in live mode: vyos (VyOS OS login + trusted-proxy mTLS), mtls, or off")
	interval := flags.Duration("interval", time.Second, "telemetry sampling interval in live mode")
	dataPath := flags.String("data-path", "auto", "persistent vyview.ring path (auto, none, or file path)")
	profile := flags.String("profile", "lean", "storage profile for vyview.ring: lean, compact, or full")
	probeSock := flags.String("probe-sock", probe.DefaultSocketPath, "UNIX socket path for vyview-probe (set to 'none' to disable)")
	speedTests := flags.Bool("speedtest", true, "run scheduled WAN bandwidth tests in live mode once an internet connection is detected; each full run moves several GB (-speedtest=false turns them off)")
	netspeedBin := flags.String("netspeed", "", "deprecated and ignored: the speed-test providers are built in and on by default")
	speedInterval := flags.Duration("speedtest-interval", time.Hour, "interval between WAN speed-test runs (0 disables)")
	speedProviders := flags.String("speedtest-providers", "", "comma-separated speed-test providers to run (default: ookla,fast,fastly,cloudflare,mlab,waveform)")
	podmanState := flags.String("podman-state", containers.DefaultStatePath, "Podman snapshot file written by podman-export mode and read by probe mode")
	updateURL := flags.String("update-url", release.DefaultFeedURL, "release feed (version.json) checked every 12 h for a newer vyview; 'none' disables")
	showVersion := flags.Bool("version", false, "print the vyview version and exit")
	_ = flags.Parse(os.Args[1:])

	if *showVersion {
		fmt.Println("vyview", release.Version)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *mode == "probe" {
		log.Printf("vyview-probe %s read-only UNIX socket: %s", release.Version, *probeSock)
		srv := &probe.Server{PodmanState: *podmanState}
		if err := srv.ListenAndServe(ctx, *probeSock); err != nil {
			log.Fatalf("vyview-probe failed: %v", err)
		}
		return
	}

	if *mode == "podman-export" {
		log.Printf("vyview-podman %s read-only Podman snapshot: %s every %s", release.Version, *podmanState, containers.DefaultExportInterval)
		src := &containers.Source{}
		if err := containers.Export(ctx, src, *podmanState, containers.DefaultExportInterval, log.Printf); err != nil {
			log.Fatalf("vyview-podman failed: %v", err)
		}
		return
	}

	if *unixSock == "" {
		host, _, err := net.SplitHostPort(*addr)
		if err != nil {
			log.Fatalf("invalid listen address: %v", err)
		}
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			if *mode == "live" && *authMode == "vyos" {
				log.Fatal("VyOS password login requires an HTTPS reverse proxy with -unix, or a loopback listener")
			}
			if !*allowLAN {
				log.Fatal("server must listen on a loopback IP address (pass -allow-lan or -unix)")
			}
		}
	}

	log.Printf("vyview %s", release.Version)
	uiOpts, err := startUpdateCheck(ctx, *updateURL)
	if err != nil {
		log.Fatal(err)
	}

	var ringStore *ring.Store
	var ringFile *storage.RingFile
	var handler http.Handler
	listenDesc := "http://" + *addr
	if *unixSock != "" {
		listenDesc = "unix://" + *unixSock
	}
	switch *mode {
	case "demo":
		handler, err = demo.HandlerWithOptions(demo.Fixtures{}, uiOpts)
		if err != nil {
			log.Fatalf("initialize demo: %v", err)
		}
		log.Printf("Demo data only: %s", listenDesc)
	case "live":
		ringStore = ring.NewStore(3600)
		targetPath := *dataPath
		if targetPath == "auto" {
			targetPath = storage.DefaultDataPath()
		}
		if targetPath != "" && targetPath != "none" {
			rf, openErr := storage.Open(storage.Options{
				Path:    targetPath,
				Profile: storage.ParseProfile(*profile),
			})
			if openErr != nil {
				log.Printf("vyview.ring fallback to live-only (%s): %v", targetPath, openErr)
				ringStore.AttachStorage(nil, openErr.Error())
			} else {
				ringFile = rf
				ringStore.AttachStorage(rf, "")
				h := rf.Health()
				log.Printf("Persistent datastore: %s (%s, %d MiB, %d series, %d T2 slots)",
					h.Path, h.Profile, h.FileBytes>>20, h.SeriesCount, h.T2SlotsWritten)
			}
		}
		hub := sse.NewHub()
		sampler := ring.NewHostSampler(ringStore, *interval)
		sampler.OnSample = hub.Notify
		sampler.SampleOnce()
		go sampler.Run(ctx)
		prov := live.NewProviderWithHub(ringStore, hub)
		prov.SampleInterval = sampler.Interval
		diagCol := diag.NewCollector(ringStore)
		prov.Diag = diagCol
		go diagCol.Run(ctx)
		var pc *probe.Client
		if *probeSock != "" && *probeSock != "none" {
			pc = probe.NewClient(*probeSock)
			prov.Probe = pc
		}
		if *netspeedBin != "" {
			log.Printf("-netspeed is deprecated and ignored: the speed-test providers are built in and on by default")
		}
		prov.WAN = wan.NewService(startSpeedTests(ctx, ringStore, *speedTests, *speedInterval, *speedProviders))
		uiHandler, err := demo.HandlerWithOptions(prov, uiOpts)
		if err != nil {
			log.Fatalf("initialize live mode: %v", err)
		}
		rootMux := http.NewServeMux()
		rootMux.Handle("GET /metrics", metrics.Handler(ringStore, pc))
		rootMux.Handle("/", uiHandler)
		handler = rootMux

		switch *authMode {
		case "off":
		case "vyos", "mtls":
			host := "vyos"
			if snap, ok := ringStore.Latest(); ok && snap.System.Hostname != "" {
				host = snap.System.Hostname
			}
			var verifyFn auth.Verifier
			if pc != nil {
				verifyFn = pc.VerifyAuth
			}
			mgr := auth.NewManager(auth.Config{
				Mode:       *authMode,
				TrustProxy: *unixSock != "",
				Hostname:   host,
				Verify:     verifyFn,
			})
			handler = mgr.Wrap(handler)
			log.Printf("Authentication enabled: mode=%s trustProxy=%v", *authMode, *unixSock != "")
		default:
			log.Fatalf("unknown -auth %q (expected off, vyos, or mtls)", *authMode)
		}
		log.Printf("Live read-only telemetry (%s interval, SSE + /metrics enabled): %s", *interval, listenDesc)
	default:
		log.Fatalf("unknown -mode %q (expected demo, live, or probe)", *mode)
	}

	var ln net.Listener
	if *unixSock != "" {
		if err := os.MkdirAll(filepath.Dir(*unixSock), 0o750); err != nil {
			log.Fatalf("create unix socket dir: %v", err)
		}
		_ = os.Remove(*unixSock)
		ln, err = net.Listen("unix", *unixSock)
		if err != nil {
			log.Fatalf("listen unix %s: %v", *unixSock, err)
		}
		// Allow reverse proxy (e.g. VyOS nginx / www-data) to connect to the local UNIX socket.
		if err := os.Chmod(*unixSock, 0o666); err != nil {
			log.Fatalf("chmod unix %s: %v", *unixSock, err)
		}
		defer os.Remove(*unixSock)
	} else {
		ln, err = net.Listen("tcp", *addr)
		if err != nil {
			log.Fatalf("listen tcp %s: %v", *addr, err)
		}
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	shutdownDone := make(chan struct{})
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutCtx)
		close(shutdownDone)
	}()

	if err := server.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
	<-shutdownDone
	if ringStore != nil {
		if err := ringStore.FlushStorage(); err != nil {
			log.Printf("flush vyview.ring: %v", err)
		}
	}
	if ringFile != nil {
		if err := ringFile.Close(); err != nil {
			log.Printf("close vyview.ring: %v", err)
		}
	}
}

// startUpdateCheck polls the release feed in the background so the header can
// show when a newer vyview is published.
func startUpdateCheck(ctx context.Context, feed string) (demo.Options, error) {
	if feed == "" || feed == "none" {
		log.Print("update check disabled")
		return demo.Options{}, nil
	}
	checker, err := release.NewChecker(feed, release.Version)
	if err != nil {
		return demo.Options{}, fmt.Errorf("invalid -update-url: %w", err)
	}
	go checker.Run(ctx)
	log.Printf("update check: %s every 12h", feed)
	return demo.Options{Release: checker.Status}, nil
}

// speedTestMemoryLimit is the Go soft memory limit while speed tests are
// enabled: the providers run in this process, and waveform's garbage would
// otherwise grow the heap far past its live size between collections.
const speedTestMemoryLimit = 96 << 20

// startSpeedTests schedules the built-in bandwidth providers. An invalid
// provider list only disables speed tests so the dashboard still starts.
func startSpeedTests(ctx context.Context, store *ring.Store, enabled bool, interval time.Duration, providerList string) *wan.SpeedTester {
	switch {
	case !enabled:
		log.Print("WAN speed tests: off (-speedtest=false)")
		return nil
	case interval <= 0:
		log.Print("WAN speed tests: off (-speedtest-interval 0)")
		return nil
	}
	providers, err := speedtest.Select(providerList)
	if err != nil {
		log.Printf("speed tests disabled: %v", err)
		return nil
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(speedTestMemoryLimit)
	}
	names := make([]string, len(providers))
	for i, p := range providers {
		names[i] = p.Name
	}
	if n := store.LoadSpeedHistory(names); n > 0 {
		log.Printf("WAN speed tests: restored %d earlier runs from the ring", n)
	}
	tester := wan.NewSpeedTester(providers, interval)
	tester.OnRun = func(run wan.SpeedRun) { store.RecordSpeedtest(speedPoint(run)) }
	go tester.Run(ctx)
	log.Printf("WAN speed tests: %s every %s, first run in %s; each run waits for an internet connection", strings.Join(names, ","), interval, tester.FirstDelay)
	return tester
}

// speedPoint converts a run to history: provider medians plus each usable
// provider's result, with values it did not report left as NaN.
func speedPoint(run wan.SpeedRun) ring.SpeedPoint {
	down, up, latency := run.Medians()
	point := ring.SpeedPoint{At: run.Done, DownBps: down, UpBps: up, LatencyMs: latency}
	reported := func(v float64) float64 {
		if v > 0 {
			return v
		}
		return math.NaN()
	}
	for _, r := range run.Results {
		if r.Usable() {
			point.Providers = append(point.Providers, ring.ProviderSpeed{Name: r.Provider,
				DownBps: reported(r.DownBps), UpBps: reported(r.UpBps), LatencyMs: reported(r.LatencyMs), JitterMs: reported(r.JitterMs)})
		}
	}
	return point
}
