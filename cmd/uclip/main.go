package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/narasaka/universal-clipboard/internal/clipboard"
	"github.com/narasaka/universal-clipboard/internal/config"
	"github.com/narasaka/universal-clipboard/internal/protocol"
	usync "github.com/narasaka/universal-clipboard/internal/sync"
	"github.com/narasaka/universal-clipboard/internal/tailscale"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)

	cli.VersionPrinter = printVersion
	if err := command().Run(context.Background(), os.Args); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printVersion(c *cli.Command) {
	origin := ""
	if usync.Release == "" {
		origin = ", built from source"
	}
	fmt.Fprintf(c.Writer, "uclip %s (%s/%s%s)\n", usync.Version, runtime.GOOS, runtime.GOARCH, origin)
}

func command() *cli.Command {
	cmd := &cli.Command{
		Name:    "uclip",
		Usage:   "Sync your clipboard across Linux, macOS, Windows, iPhone and Android",
		Version: usync.Version,
		Commands: []*cli.Command{
			{Name: "setup", Usage: "Start sync now and at login", Flags: setupFlags(), Action: runSetup},
			{Name: "upgrade", Usage: "Install the latest stable UClip release", Action: runUpgrade,
				Flags: []cli.Flag{&cli.BoolFlag{Name: "check", Usage: "Check for a newer release without installing it"}, &cli.BoolFlag{Name: "automatic", Hidden: true}},
			},
			{Name: "start", Usage: "Resume background sync without pairing again", Action: runService,
				Flags: phoneFlags("enable iPhone sync and start the background service", "enable Android sync and start the background service"),
			},
			{Name: "stop", Usage: "Stop background sync until you start it or log in again", Action: runService,
				Flags: phoneFlags("pause only iPhone sync, also after login", "pause only Android sync, also after login"),
			},
			{
				Name: "up", Aliases: []string{"daemon", "run"}, Usage: "Run sync in the foreground (Ctrl+C to stop)", Action: runDaemon,
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "config", Value: config.DefaultPath(), Usage: "path to config.json"},
					&cli.IntFlag{Name: "port", Usage: "HTTP listen port (default 8377)", HideDefault: true},
					&cli.StringFlag{Name: "mode", Usage: "tailscale, relay or hybrid"},
					&cli.StringFlag{Name: "relay", Usage: "relay server base URL"},
					&cli.StringFlag{Name: "secret", Usage: "shared E2EE secret (defaults to UCLIP_SECRET)"},
					&cli.StringFlag{Name: "room", Usage: "room name"},
					&cli.StringFlag{Name: "peers", Usage: "comma-separated static peers (host:port)"},
					&cli.StringFlag{Name: "listen", Usage: "override listen address (host:port)"},
					&cli.BoolFlag{Name: "pull-on-start", Usage: "pull latest clipboard from online peers on startup"},
					&cli.BoolFlag{Name: "images", Usage: "enable image syncing (experimental)"},
					&cli.BoolFlag{Name: "files", Usage: "enable file syncing (experimental)"},
				},
			},
			{
				Name: "relay", Usage: "Run a standalone encrypted relay", Action: runRelay,
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "listen", Value: fmt.Sprintf(":%d", config.DefaultPort), Usage: "address to listen on"},
					&cli.IntFlag{Name: "max-mb", Value: 50, Usage: "maximum payload size in MiB"},
				},
			},
			{
				Name: "status", Usage: "Show daemon health, peers and sync stats", Action: runStatus,
				Flags: []cli.Flag{
					&cli.IntFlag{Name: "port", Value: config.DefaultPort, Usage: "local daemon port"},
					&cli.BoolFlag{Name: "json", Usage: "output raw JSON"},
				},
			},
			{Name: "peers", Usage: "List discovered Tailscale peers", Action: runPeers},
			{Name: "copy", Usage: "Copy text or stdin to the local clipboard", ArgsUsage: "[text]", SkipFlagParsing: true, HideHelp: true, Action: runCopy},
			{Name: "paste", Usage: "Print the local clipboard", Action: runPaste},
			{Name: "keygen", Usage: "Generate a random 256-bit E2EE secret", Action: runKeygen},
			{Name: "doctor", Usage: "Check the clipboard backend and Tailscale", Action: runDoctor},
			{Name: "version", Usage: "Print version information", Action: func(_ context.Context, c *cli.Command) error {
				printVersion(c)
				return nil
			}},
		},
	}
	addPlatformCommands(cmd)
	return cmd
}

func usePhoneBridges(c *cli.Command) bool {
	return c.String("config") == config.DefaultPath() && c.String("listen") == "" && c.Int("port") == 0
}

var openClipboard = clipboard.New

func runDaemon(ctx context.Context, c *cli.Command) error {
	if c.NumFlags() == 0 && migrateOnServiceStart() {
		return nil
	}
	cfg, err := config.Load(c.String("config"))
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if port := c.Int("port"); port > 0 {
		cfg.Port = port
	}
	mode := c.String("mode")
	if mode != "" {
		cfg.Mode = mode
	}
	if relay := c.String("relay"); relay != "" {
		cfg.RelayURL = relay
		if mode == "" && cfg.Mode == "tailscale" {
			cfg.Mode = "hybrid"
		}
	}
	if secret := c.String("secret"); secret != "" {
		cfg.Secret = secret
	} else if envSecret := os.Getenv("UCLIP_SECRET"); envSecret != "" {
		cfg.Secret = envSecret
	}
	if room := c.String("room"); room != "" {
		cfg.Room = room
	}
	for _, p := range strings.Split(c.String("peers"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			cfg.StaticPeers = append(cfg.StaticPeers, p)
		}
	}
	cfg.PullOnStart = cfg.PullOnStart || c.Bool("pull-on-start")
	cfg.SyncImages = cfg.SyncImages || c.Bool("images")
	cfg.SyncFiles = cfg.SyncFiles || c.Bool("files")

	cipher, err := protocol.NewCipher(cfg.Secret, cfg.Room)
	if err != nil {
		return fmt.Errorf("init crypto: %w", err)
	}

	backend, err := openClipboard(clipboard.Options{
		ServeCopy:       usePhoneBridges(c),
		MaxBytes:        cfg.MaxPayloadBytes(),
		SyncImages:      cfg.SyncImages,
		SyncFiles:       cfg.SyncFiles,
		SyncRemoteApple: cfg.SyncRemoteApple,
		PollInterval:    time.Duration(cfg.PollIntervalMs) * time.Millisecond,
		CacheDir:        config.CacheDir(),
	})
	if err != nil {
		// A legacy unit can fail before status is reachable. Include the
		// migration instructions alongside the backend error in the journal.
		if c.NumFlags() == 0 {
			checkDisplayMigration()
		}
		return fmt.Errorf("init clipboard backend: %w", err)
	}
	defer backend.Close()

	logger := log.New(os.Stdout, "[uclip] ", log.LstdFlags)
	engine := usync.NewEngine(cfg, backend, logger)

	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	disc := tailscale.NewDiscoverer()
	mesh := usync.NewMeshTransport(cfg, engine, cipher, disc, logger)

	useMesh := cfg.Mode == "tailscale" || cfg.Mode == "hybrid" || cfg.Mode == ""
	useRelay := (cfg.Mode == "relay" || cfg.Mode == "hybrid") && cfg.RelayURL != ""

	if useMesh {
		engine.AddTransport(mesh)
	}
	if err := mesh.Start(ctx, c.String("listen")); err != nil {
		var op *net.OpError
		if errors.Is(err, errAddrInUse) && errors.As(err, &op) {
			if addr, ok := op.Addr.(*net.TCPAddr); ok {
				return handleOccupiedPort(ctx, addr, cfg.DeviceID, c.NumFlags() > 0)
			}
		}
		return fmt.Errorf("start mesh server: %w", err)
	}
	defer func() {
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		_ = mesh.Close(sctx)
	}()

	if useRelay {
		rt := usync.NewRelayTransport(cfg, engine, cipher, logger)
		engine.AddTransport(rt)
		rt.Start(ctx)
	}

	// Phone bridges run inside this service and stop with it.
	var phones sync.WaitGroup
	defer func() {
		cancel()
		done := make(chan struct{})
		go func() { phones.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			logger.Print("timed out stopping phone sync")
		}
	}()
	// Pairings belong to the default profile and use its local HTTP listener.
	if usePhoneBridges(c) {
		startAndroid(ctx, cfg, logger, &phones)
		if !c.Bool("external-iphone") {
			startIPhone(ctx, cfg, logger, &phones)
		}
	}

	if err := notifyReady(); err != nil {
		return fmt.Errorf("signal service readiness: %w", err)
	}
	logger.Printf("uclip %s started on %s (%s) mode=%s encrypted=%v",
		usync.Version, cfg.DeviceName, runtime.GOOS, cfg.Mode, cipher != nil)

	if err := engine.Run(ctx); err != nil && err != context.Canceled {
		return err
	}
	logger.Printf("shutting down cleanly")
	return nil
}

// Type=notify makes systemctl wait for the clipboard and local status
// listener before reporting a successful start to setup or make install.
func notifyReady() error {
	socket := os.Getenv("NOTIFY_SOCKET")
	if runtime.GOOS != "linux" || socket == "" {
		return nil
	}
	conn, err := net.Dial("unixgram", socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte("READY=1"))
	return err
}

// Only acknowledge a duplicate start when the listener is this device's daemon.
func handleOccupiedPort(ctx context.Context, addr *net.TCPAddr, deviceID string, hasFlags bool) error {
	target := *addr
	if len(target.IP) == 0 || target.IP.IsUnspecified() {
		target.IP = net.IPv4(127, 0, 0, 1)
	}
	if !target.IP.IsLoopback() || deviceID == "" || daemonHealth(ctx, target.String()).DeviceID != deviceID {
		return fmt.Errorf("port %d is already in use. Stop the service using it or choose another port with --port", addr.Port)
	}

	fmt.Println(successTitle(fmt.Sprintf("UClip is already running on port %d.", addr.Port)))
	if hasFlags {
		fmt.Println("  The running daemon's settings are unchanged.")
	}
	fmt.Println("  Check sync with", statusCommand(addr.Port))
	return nil
}

func statusCommand(port int) string {
	if port != config.DefaultPort {
		return fmt.Sprintf("uclip status --port %d", port)
	}
	return "uclip status"
}

func daemonHealth(ctx context.Context, address string) protocol.PeerHealth {
	client := http.Client{
		Timeout:       time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/v1/health", nil)
	if err != nil {
		return protocol.PeerHealth{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return protocol.PeerHealth{}
	}
	defer resp.Body.Close()
	var health protocol.PeerHealth
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&health) != nil || health.Version == "" {
		return protocol.PeerHealth{}
	}
	return health
}

func runRelay(ctx context.Context, c *cli.Command) error {
	listen, maxMB := c.String("listen"), c.Int("max-mb")
	logger := log.New(os.Stdout, "[uclip-relay] ", log.LstdFlags)
	srv := usync.NewRelayServer(maxMB<<20, logger)

	httpSrv := &http.Server{
		Addr:              listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	go func() {
		<-ctx.Done()
		srv.Close()
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		_ = httpSrv.Shutdown(sctx)
	}()

	logger.Printf("E2EE relay server listening on %s (in-memory only, max %d MiB)", listen, maxMB)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func runStatus(_ context.Context, c *cli.Command) error {
	if !c.Bool("json") {
		checkDisplayMigration()
	}
	port := c.Int("port")
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/v1/status", port))
	if err != nil {
		return fmt.Errorf("daemon not reachable on 127.0.0.1:%d (%w) — run `uclip start` for background sync or `uclip up` in the foreground", port, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if c.Bool("json") {
		fmt.Println(string(body))
		return nil
	}

	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil {
		return err
	}

	fmt.Printf("uclip %v — %v (%v)\n", data["version"], data["device"], data["os"])
	fmt.Printf("  Backend:   %v\n", data["backend"])
	fmt.Printf("  Mode:      %v (E2EE: %v)\n", data["mode"], data["encrypted"])

	if stats, ok := data["stats"].(map[string]any); ok {
		fmt.Printf("  Synced:    sent=%v received=%v via_ios_continuity=%v echoes_suppressed=%v\n",
			stats["sent_count"], stats["received_count"], stats["continuity_count"], stats["suppressed_echoes"])
		if lo, ok := stats["last_origin"]; ok && lo != "" {
			fmt.Printf("  Last item: %v (%v bytes) from %v\n", stats["last_kind"], stats["last_bytes"], lo)
		}
	}

	if peers, ok := data["sync_peers"].([]any); ok {
		fmt.Printf("  Sync peers (%d):\n", len(peers))
		for _, raw := range peers {
			if p, ok := raw.(map[string]any); ok {
				state := "waiting"
				if r, _ := p["reachable"].(bool); r {
					state = "CONNECTED"
				}
				fmt.Printf("    - %-16v %-22v [%-7v] %s\n", p["host_name"], p["address"], p["os"], state)
			}
		}
	}

	return nil
}

func runPeers(ctx context.Context, _ *cli.Command) error {
	disc := tailscale.NewDiscoverer()
	if !disc.Available() {
		return fmt.Errorf("Tailscale unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	snap, err := disc.Refresh(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("Self: %s (%s) IP=%s\n\n", snap.Self.HostName, snap.Self.OS, snap.Self.PrimaryIP())
	for _, p := range snap.Peers {
		state := "offline"
		if p.Online {
			state = "online"
		}
		note := ""
		if strings.EqualFold(p.OS, "ios") && runtime.GOOS != "darwin" {
			note = " (native iPhone sync uses USB or local Wi-Fi)"
		} else if strings.EqualFold(p.OS, "macos") {
			note = " (bridges iOS Universal Clipboard <-> Linux)"
		}
		fmt.Printf("  %-18s %-16s %-8s %-7s%s\n", p.HostName, p.PrimaryIP(), p.OS, state, note)
	}
	return nil
}

func runCopy(ctx context.Context, c *cli.Command) error {
	args := c.Args().Slice()
	var data []byte
	var err error
	if len(args) > 0 && args[0] != "-" {
		data = []byte(strings.Join(args, " "))
	} else {
		data, err = io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
	}
	return clipboard.CopyText(ctx, data)
}

func runPaste(ctx context.Context, _ *cli.Command) error {
	cfg, err := config.Load(config.DefaultPath())
	if err != nil {
		return err
	}
	backend, err := openClipboard(clipboard.Options{
		MaxBytes:        cfg.MaxPayloadBytes(),
		SyncImages:      true,
		SyncFiles:       true,
		SyncRemoteApple: true,
		CacheDir:        config.CacheDir(),
	})
	if err != nil {
		return err
	}
	defer backend.Close()
	item, err := backend.Read(ctx)
	if err != nil {
		return err
	}
	if item == nil {
		return nil
	}
	_, err = os.Stdout.Write(item.Data)
	return err
}

func runKeygen(context.Context, *cli.Command) error {
	sec, err := protocol.GenerateSecret()
	if err != nil {
		return err
	}
	fmt.Println(sec)
	return nil
}

func runDoctor(ctx context.Context, _ *cli.Command) error {
	fmt.Printf("uclip doctor (%s/%s)\n\n", runtime.GOOS, runtime.GOARCH)
	checkDisplayMigration()

	cfg, err := config.Load(config.DefaultPath())
	if err != nil {
		fmt.Printf("[FAIL] Config (%s): %v\n", config.DefaultPath(), err)
	} else {
		fmt.Printf("[OK]   Config: %s (mode=%s, port=%d)\n", config.DefaultPath(), cfg.Mode, cfg.Port)
	}

	backend, err := openClipboard(clipboard.Options{
		MaxBytes:        protocol.DefaultMaxPayloadBytes,
		SyncImages:      true,
		SyncFiles:       true,
		SyncRemoteApple: true,
		CacheDir:        config.CacheDir(),
	})
	if err != nil {
		fmt.Printf("[FAIL] Clipboard backend: %v\n", err)
	} else {
		fmt.Printf("[OK]   Clipboard backend: %s\n", backend.Name())
		_ = backend.Close()
	}

	warnSharedPairing()
	switch runtime.GOOS {
	case "linux":
		fmt.Println("[INFO] For iPhone or Android sync, check journalctl --user -u uclip -u uclip-iphone -n 20.")
	case "windows":
		fmt.Println(`[INFO] For iPhone or Android sync, check Get-Content -Tail 20 "$env:LOCALAPPDATA\uclip\uclip.log".`)
	}

	disc := tailscale.NewDiscoverer()
	if !disc.Available() {
		fmt.Println("[INFO] Tailscale unavailable. Desktop peers can use relay mode.")
	} else {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		snap, err := disc.Refresh(ctx)
		if err != nil {
			fmt.Printf("[WARN] Tailscale status error: %v\n", err)
		} else {
			fmt.Printf("[OK]   Tailscale connected: %s (%s)\n", snap.Self.HostName, snap.Self.PrimaryIP())
			var macs, iosCount, linuxCount int
			for _, p := range snap.Peers {
				if !p.Online {
					continue
				}
				switch strings.ToLower(p.OS) {
				case "macos":
					macs++
				case "ios":
					iosCount++
				case "linux":
					linuxCount++
				}
			}
			fmt.Printf("       Online tailnet peers: %d macOS, %d iOS, %d Linux\n", macs, iosCount, linuxCount)
		}
	}
	return nil
}
