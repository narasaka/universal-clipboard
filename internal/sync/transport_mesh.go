package sync

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/narasaka/universal-clipboard/internal/config"
	"github.com/narasaka/universal-clipboard/internal/protocol"
	"github.com/narasaka/universal-clipboard/internal/tailscale"
)

// PeerStatus describes a known sync peer for `uclip status` / `uclip peers`.
type PeerStatus struct {
	HostName   string    `json:"host_name"`
	Address    string    `json:"address"`
	OS         string    `json:"os"`
	Source     string    `json:"source"` // "tailscale" or "static"
	Reachable  bool      `json:"reachable"`
	LastSeenAt time.Time `json:"last_seen_at,omitempty"`
	LastError  string    `json:"last_error,omitempty"`
}

// MeshTransport handles direct peer-to-peer HTTP clipboard syncing over Tailscale (or static peers)
// and serves the control and phone helper APIs.
type MeshTransport struct {
	cfg        *config.Config
	engine     *Engine
	cipher     *protocol.Cipher
	discoverer *tailscale.Discoverer
	httpClient *http.Client
	logger     *log.Logger

	mu      sync.RWMutex
	peers   map[string]*peerState // keyed by addr host:port
	servers []*http.Server

	iphoneStreams  atomic.Int32
	androidStreams atomic.Int32
}

type peerState struct {
	status      PeerStatus
	nextProbeAt time.Time
	failCount   int
}

// NewMeshTransport constructs a Tailscale P2P mesh transport & HTTP server.
func NewMeshTransport(cfg *config.Config, engine *Engine, cipher *protocol.Cipher, disc *tailscale.Discoverer, logger *log.Logger) *MeshTransport {
	if logger == nil {
		logger = log.Default()
	}
	return &MeshTransport{
		cfg:        cfg,
		engine:     engine,
		cipher:     cipher,
		discoverer: disc,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
			Transport: &http.Transport{
				MaxIdleConnsPerHost: 4,
				IdleConnTimeout:     90 * time.Second,
			},
		},
		logger: logger,
		peers:  make(map[string]*peerState),
	}
}

func (m *MeshTransport) Name() string {
	return "tailscale-mesh"
}

// Start binds HTTP listeners on Tailscale IP(s) and 127.0.0.1, then starts peer discovery.
func (m *MeshTransport) Start(ctx context.Context, listenOverride string) error {
	mux := m.routes()

	var addrs []string
	if listenOverride != "" {
		addrs = append(addrs, listenOverride)
	} else {
		// Always bind localhost for local CLI (`uclip status`, `uclip peers`).
		addrs = append(addrs, fmt.Sprintf("127.0.0.1:%d", m.cfg.Port))
		if m.discoverer != nil && m.discoverer.Available() {
			if snap, err := m.discoverer.Refresh(ctx); err == nil {
				for _, ip := range snap.Self.TailscaleIPs {
					addrs = append(addrs, net.JoinHostPort(ip, strconv.Itoa(m.cfg.Port)))
				}
			} else {
				m.logger.Printf("tailscale status unavailable (%v); binding 0.0.0.0:%d", err, m.cfg.Port)
				addrs = []string{fmt.Sprintf(":%d", m.cfg.Port)}
			}
		} else {
			addrs = []string{fmt.Sprintf(":%d", m.cfg.Port)}
		}
	}

	for _, addr := range addrs {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			// If IPv6 Tailscale bind fails on a host without IPv6, keep going if IPv4 succeeded.
			if len(m.servers) > 0 {
				m.logger.Printf("optional listen on %s skipped: %v", addr, err)
				continue
			}
			return fmt.Errorf("listen %s: %w", addr, err)
		}
		srv := &http.Server{
			Handler:           mux,
			ReadHeaderTimeout: 10 * time.Second,
		}
		m.servers = append(m.servers, srv)
		m.logger.Printf("listening on http://%s", ln.Addr().String())
		go func(s *http.Server, l net.Listener) {
			if err := s.Serve(l); err != nil && err != http.ErrServerClosed {
				m.logger.Printf("http server %s stopped: %v", l.Addr().String(), err)
			}
		}(srv, ln)
	}

	go m.discoveryLoop(ctx)
	return nil
}

// Close shuts down all HTTP listeners gracefully.
func (m *MeshTransport) Close(ctx context.Context) error {
	for _, s := range m.servers {
		_ = s.Shutdown(ctx)
	}
	return nil
}

// PeerStatuses returns the current discovered peers and their health.
func (m *MeshTransport) PeerStatuses() []PeerStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PeerStatus, 0, len(m.peers))
	for _, p := range m.peers {
		out = append(out, p.status)
	}
	return out
}

// Publish pushes a clipboard item to every known peer concurrently.
func (m *MeshTransport) Publish(ctx context.Context, item *protocol.ClipboardItem) error {
	room := m.cfg.Room
	if m.cipher != nil {
		room = m.cipher.RoomID()
	}
	pkt, err := protocol.EncodePacket(item, room, m.cipher)
	if err != nil {
		return err
	}

	targets := m.activeTargets()
	if len(targets) == 0 {
		// Trigger a quick discovery refresh in case a peer just came online.
		m.refreshPeers(ctx)
		targets = m.activeTargets()
	}

	var wg sync.WaitGroup
	for _, addr := range targets {
		wg.Add(1)
		go func(peerAddr string) {
			defer wg.Done()
			if err := m.pushToPeer(ctx, peerAddr, pkt); err != nil {
				m.markPeerFailure(peerAddr, err)
			} else {
				m.markPeerSuccess(peerAddr, "")
			}
		}(addr)
	}
	wg.Wait()
	return nil
}

func (m *MeshTransport) activeTargets() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	now := time.Now()
	var targets []string
	for addr, ps := range m.peers {
		if ps.status.Reachable || now.After(ps.nextProbeAt) {
			targets = append(targets, addr)
		}
	}
	return targets
}

func (m *MeshTransport) pushToPeer(ctx context.Context, addr string, pkt []byte) error {
	url := fmt.Sprintf("http://%s/v1/clipboard", addr)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(pkt))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Uclip-Device", m.cfg.DeviceID)
	if m.cipher != nil {
		req.Header.Set("Authorization", "Bearer "+m.cipher.AuthToken())
	}

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("peer %s returned HTTP %d", addr, resp.StatusCode)
	}
	return nil
}

func (m *MeshTransport) discoveryLoop(ctx context.Context) {
	m.refreshPeers(ctx)
	m.probePeers(ctx, m.cfg.PullOnStart)

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.refreshPeers(ctx)
			m.probePeers(ctx, false)
		}
	}
}

func (m *MeshTransport) refreshPeers(ctx context.Context) {
	seen := make(map[string]bool)

	// 1. Static peers from config
	for _, raw := range m.cfg.StaticPeers {
		addr := raw
		if !strings.Contains(addr, ":") {
			addr = net.JoinHostPort(addr, strconv.Itoa(m.cfg.Port))
		}
		seen[addr] = true
		m.mu.Lock()
		if _, exists := m.peers[addr]; !exists {
			m.peers[addr] = &peerState{
				status: PeerStatus{
					HostName: raw,
					Address:  addr,
					Source:   "static",
				},
			}
		}
		m.mu.Unlock()
	}

	// 2. Auto-discovered Tailscale peers
	if m.discoverer != nil && m.discoverer.Available() {
		if _, err := m.discoverer.Refresh(ctx); err == nil {
			for _, p := range m.discoverer.SameUserSyncPeers(m.cfg.ExcludePeers) {
				ip := p.PrimaryIP()
				if ip == "" {
					continue
				}
				addr := net.JoinHostPort(ip, strconv.Itoa(m.cfg.Port))
				seen[addr] = true
				m.mu.Lock()
				if existing, ok := m.peers[addr]; ok {
					existing.status.HostName = p.HostName
					existing.status.OS = p.OS
				} else {
					m.peers[addr] = &peerState{
						status: PeerStatus{
							HostName: p.HostName,
							Address:  addr,
							OS:       p.OS,
							Source:   "tailscale",
						},
					}
				}
				m.mu.Unlock()
			}
		}
	}

	// Remove peers that went offline in Tailscale
	m.mu.Lock()
	for addr, ps := range m.peers {
		if ps.status.Source == "tailscale" && !seen[addr] {
			delete(m.peers, addr)
		}
	}
	m.mu.Unlock()
}

func (m *MeshTransport) probePeers(ctx context.Context, pullLatest bool) {
	m.mu.RLock()
	now := time.Now()
	var toProbe []string
	for addr, ps := range m.peers {
		if ps.status.Reachable || now.After(ps.nextProbeAt) {
			toProbe = append(toProbe, addr)
		}
	}
	m.mu.RUnlock()

	for _, addr := range toProbe {
		go func(peerAddr string) {
			pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(pctx, http.MethodGet, fmt.Sprintf("http://%s/v1/health", peerAddr), nil)
			if err != nil {
				return
			}
			if m.cipher != nil {
				req.Header.Set("Authorization", "Bearer "+m.cipher.AuthToken())
			}
			resp, err := m.httpClient.Do(req)
			if err != nil {
				m.markPeerFailure(peerAddr, err)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				m.markPeerFailure(peerAddr, fmt.Errorf("HTTP %d", resp.StatusCode))
				return
			}
			var health protocol.PeerHealth
			if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
				m.markPeerFailure(peerAddr, err)
				return
			}
			if health.DeviceID == m.cfg.DeviceID {
				// Ignore self
				m.mu.Lock()
				delete(m.peers, peerAddr)
				m.mu.Unlock()
				return
			}
			m.markPeerSuccess(peerAddr, health.OS)
			if pullLatest && health.LatestHash != "" {
				latest := m.engine.Latest()
				if latest == nil || (health.LatestTS > latest.Timestamp && health.LatestHash != latest.Hash) {
					m.pullLatestFromPeer(ctx, peerAddr)
				}
			}
		}(addr)
	}
}

func (m *MeshTransport) pullLatestFromPeer(ctx context.Context, addr string) {
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, fmt.Sprintf("http://%s/v1/clipboard/latest", addr), nil)
	if err != nil {
		return
	}
	if m.cipher != nil {
		req.Header.Set("Authorization", "Bearer "+m.cipher.AuthToken())
	}
	resp, err := m.httpClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return
	}
	defer resp.Body.Close()
	raw, err := protocol.ReadLimited(resp.Body, m.cfg.MaxPayloadBytes()+(1<<20))
	if err != nil {
		return
	}
	item, _, err := protocol.DecodePacket(raw, m.cipher, m.cfg.MaxPayloadBytes())
	if err != nil {
		return
	}
	_, _ = m.engine.HandleRemoteItem(ctx, item, false)
}

func (m *MeshTransport) markPeerSuccess(addr, osName string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ps, ok := m.peers[addr]; ok {
		if !ps.status.Reachable {
			m.logger.Printf("peer online: %s (%s)", ps.status.HostName, addr)
		}
		ps.status.Reachable = true
		ps.status.LastSeenAt = time.Now()
		ps.status.LastError = ""
		if osName != "" {
			ps.status.OS = osName
		}
		ps.failCount = 0
		ps.nextProbeAt = time.Time{}
	}
}

func (m *MeshTransport) markPeerFailure(addr string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ps, ok := m.peers[addr]; ok {
		ps.status.Reachable = false
		ps.status.LastError = err.Error()
		ps.failCount++
		backoff := time.Duration(ps.failCount) * 15 * time.Second
		if backoff > 2*time.Minute {
			backoff = 2 * time.Minute
		}
		ps.nextProbeAt = time.Now().Add(backoff)
	}
}

func isLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && net.ParseIP(host).IsLoopback()
}

func (m *MeshTransport) authorize(r *http.Request) bool {
	if isLoopback(r) {
		return true
	}
	if m.cipher != nil {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if token == "" {
			token = r.URL.Query().Get("token")
		}
		return m.cipher.VerifyToken(token)
	}

	if m.discoverer != nil && m.discoverer.Available() {
		_, ok := m.discoverer.IsSameUserIP(r.Context(), r.RemoteAddr)
		return ok
	}
	return false
}

func (m *MeshTransport) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/health", m.handleHealth)
	mux.HandleFunc("/v1/status", m.handleStatus)
	mux.HandleFunc("/v1/clipboard", m.handleClipboardPush)
	mux.HandleFunc("/v1/clipboard/latest", m.handleClipboardLatest)

	if m.cfg.IPhoneEnabled {
		mux.HandleFunc("POST /v1/ios/push", m.handleIOSPush)
		mux.HandleFunc("GET /v1/ios/stream", m.phoneStreamHandler(&m.iphoneStreams))
	}
	if m.cfg.AndroidEnabled {
		mux.HandleFunc("POST /v1/android/push", m.handleAndroidPush)
		mux.HandleFunc("GET /v1/android/stream", m.phoneStreamHandler(&m.androidStreams))
	}
	return mux
}

func (m *MeshTransport) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !m.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	h := protocol.PeerHealth{
		DeviceID:   m.cfg.DeviceID,
		DeviceName: m.cfg.DeviceName,
		OS:         runtime.GOOS,
		Version:    Version,
	}
	if isLoopback(r) {
		h.PID = os.Getpid()
	}
	if latest := m.engine.Latest(); latest != nil {
		h.LatestID = latest.ID
		h.LatestHash = latest.Hash
		h.LatestTS = latest.Timestamp
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h)
}

func (m *MeshTransport) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !m.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var tsInfo any
	if m.discoverer != nil {
		if snap := m.discoverer.Snapshot(); snap != nil {
			tsInfo = map[string]any{
				"self":  snap.Self,
				"peers": snap.Peers,
			}
		}
	}
	resp := map[string]any{
		"version":    Version,
		"device_id":  m.cfg.DeviceID,
		"device":     m.cfg.DeviceName,
		"os":         runtime.GOOS,
		"mode":       m.cfg.Mode,
		"port":       m.cfg.Port,
		"backend":    m.engine.BackendName(),
		"encrypted":  m.cipher != nil,
		"stats":      m.engine.Stats(),
		"sync_peers": m.PeerStatuses(),
		"tailscale":  tsInfo,
		"phones": map[string]bool{
			"iphone":  m.iphoneStreams.Load() > 0,
			"android": m.androidStreams.Load() > 0,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (m *MeshTransport) handleClipboardPush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !m.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	raw, err := protocol.ReadLimited(r.Body, m.cfg.MaxPayloadBytes()+(1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	item, _, err := protocol.DecodePacket(raw, m.cipher, m.cfg.MaxPayloadBytes())
	if err != nil {
		http.Error(w, "invalid packet: "+err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := m.engine.HandleRemoteItem(r.Context(), item, false); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *MeshTransport) handleClipboardLatest(w http.ResponseWriter, r *http.Request) {
	if !m.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	latest := m.engine.Latest()
	if latest == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	room := m.cfg.Room
	if m.cipher != nil {
		room = m.cipher.RoomID()
	}
	pkt, err := protocol.EncodePacket(latest, room, m.cipher)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(pkt)
}

func (m *MeshTransport) phoneStreamHandler(active *atomic.Int32) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m.handlePhoneStream(w, r, active)
	}
}

// Subscribe before acknowledging the connection. Never replay an old copy on reconnect.
func (m *MeshTransport) handlePhoneStream(w http.ResponseWriter, r *http.Request, active *atomic.Int32) {
	if !isLoopback(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := m.engine.Subscribe()
	defer unsub()
	active.Add(1)
	defer active.Add(-1)

	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	hb := time.NewTicker(25 * time.Second)
	defer hb.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-hb.C:
			_, _ = fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
		case item := <-ch:
			if len(item.Data) == 0 || (item.Kind != protocol.KindText && item.Kind != protocol.KindImage) {
				continue
			}
			if item.Kind == protocol.KindImage && !m.cfg.SyncImages {
				continue
			}
			fields := map[string]string{
				"kind":   string(item.Kind),
				"origin": item.OriginName,
			}
			if item.Kind == protocol.KindImage {
				fields["mime"] = item.MIMEType
				fields["data"] = base64.StdEncoding.EncodeToString(item.Data)
			} else {
				fields["text"] = string(item.Data)
			}
			payload, err := json.Marshal(fields)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: clip\ndata: %s\n\n", payload)
			flusher.Flush()
		}
	}
}

func (m *MeshTransport) handleIOSPush(w http.ResponseWriter, r *http.Request) {
	m.handlePhonePush(w, r, "ios-coredevice", "ios", "iPhone (CoreDevice)")
}

func (m *MeshTransport) handleAndroidPush(w http.ResponseWriter, r *http.Request) {
	m.handlePhonePush(w, r, "android-adb", "android", "Android (ADB)")
}

// The origin keeps each phone bridge from receiving its own copies back.
func (m *MeshTransport) handlePhonePush(w http.ResponseWriter, r *http.Request, device, platform, origin string) {
	if !isLoopback(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	mime := protocol.NormalizeMIME(r.Header.Get("Content-Type"))
	isImage := strings.HasPrefix(mime, "image/")
	if mime != "text/plain" && !(isImage && m.cfg.SyncImages) {
		http.Error(w, "expected plain text or image", http.StatusUnsupportedMediaType)
		return
	}
	data, err := protocol.ReadLimited(r.Body, m.cfg.MaxPayloadBytes())
	if err != nil {
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	if len(data) == 0 {
		http.Error(w, "empty payload", http.StatusBadRequest)
		return
	}

	kind := protocol.KindText
	if isImage {
		kind = protocol.KindImage
	}
	item := &protocol.ClipboardItem{Kind: kind, MIMEType: mime, Data: data}
	item.Finalize(device, platform, origin)
	if _, err := m.engine.HandleRemoteItem(r.Context(), item, true); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
