package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"echocast/internal/buildinfo"
	"echocast/internal/desktop"
	"echocast/internal/server"
	"echocast/internal/store"
	"echocast/web"
	"github.com/skip2/go-qrcode"
)

type instance struct {
	ID          string `json:"instance_id"`
	PID         int    `json:"pid"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Build       string `json:"build_time"`
	Token       string `json:"control_token"`
	TLS         bool   `json:"tls"`
	Certificate string `json:"certificate_sha256,omitempty"`
}

func (i instance) address() string {
	host := i.Host
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
		if i.Host == "::" {
			host = "::1"
		}
	}
	scheme := "http"
	if i.TLS {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(i.Port))
}
func profileDir() string {
	if dir := os.Getenv("ECHOCAST_DATA_DIR"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "EchoCast")
	case "windows":
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			return filepath.Join(base, "EchoCast")
		}
		return filepath.Join(home, "AppData", "Local", "EchoCast")
	default:
		if base := os.Getenv("XDG_DATA_HOME"); base != "" {
			return filepath.Join(base, "echocast")
		}
		return filepath.Join(home, ".local", "share", "echocast")
	}
}
func readInstance(dir string) (instance, error) {
	var i instance
	data, err := os.ReadFile(filepath.Join(dir, "instance.json"))
	if err != nil {
		return i, err
	}
	if err = json.Unmarshal(data, &i); err != nil {
		return i, err
	}
	ip := net.ParseIP(i.Host)
	if i.ID == "" || i.Token == "" || i.TLS && len(i.Certificate) != 64 || i.Port < 1 || i.Port > 65535 || i.PID < 1 || (ip == nil || !ip.IsLoopback() && !ip.IsUnspecified()) {
		return i, errors.New("invalid profile instance metadata")
	}
	return i, nil
}
func controlClient(i instance) *http.Client {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if i.TLS {
		// Profile-local pinning supports custom and self-signed certificates
		// without authenticating a different service on a recycled port.
		config.InsecureSkipVerify = true
		config.VerifyConnection = func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("missing local control certificate")
			}
			digest := sha256.Sum256(state.PeerCertificates[0].Raw)
			if hex.EncodeToString(digest[:]) != i.Certificate {
				return errors.New("local control certificate changed")
			}
			return nil
		}
	}
	return &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: config}, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}
func verifyInstance(client *http.Client, i instance) bool {
	response, err := client.Get(i.address() + "/api/v1/health")
	if err != nil {
		return false
	}
	defer response.Body.Close()
	var health struct {
		ID string `json:"instance_id"`
	}
	return response.StatusCode == 200 && json.NewDecoder(io.LimitReader(response.Body, 8192)).Decode(&health) == nil && health.ID == i.ID
}
func stopProfile(dir string) error {
	i, err := readInstance(dir)
	if err != nil {
		return err
	}
	client := controlClient(i)
	if !verifyInstance(client, i) {
		return errors.New("profile instance identity could not be verified")
	}
	request, err := http.NewRequest("POST", i.address()+"/api/v1/lifecycle/shutdown", nil)
	if err != nil {
		return err
	}
	request.Header.Set("X-EchoCast-Control-Token", i.Token)
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	response.Body.Close()
	if response.StatusCode != 202 {
		return fmt.Errorf("shutdown returned HTTP %d", response.StatusCode)
	}
	until := time.Now().Add(12 * time.Second)
	for time.Now().Before(until) {
		_, err := os.Stat(filepath.Join(dir, "instance.json"))
		if errors.Is(err, os.ErrNotExist) && !processAlive(i.PID) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("profile did not finalize within 12 seconds")
}
func openBrowser(address string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", address)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	default:
		cmd = exec.Command("xdg-open", address)
	}
	if err := cmd.Start(); err == nil {
		go cmd.Wait()
	}
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "EchoCast:", err)
		os.Exit(1)
	}
}
func run() error {
	dir := flag.String("data-dir", profileDir(), "profile directory")
	host := flag.String("host", "127.0.0.1", "listen IP (127.0.0.1, ::1, 0.0.0.0 or ::)")
	port := flag.Int("port", 17321, "listen port; 0 chooses an ephemeral port")
	bookmark := flag.String("bookmark", "", "open an echocast://open bookmark")
	noBrowser := flag.Bool("no-browser", false, "do not open the system browser")
	noExit := flag.Bool("no-auto-exit", false, "keep running without browser tabs")
	stop := flag.Bool("stop", false, "stop the instance using this profile")
	lanToken := flag.String("lan-token", "", "explicit LAN pairing secret")
	noAuth := flag.Bool("lan-no-auth", false, "allow unpaired LAN playback")
	lanControl := flag.Bool("lan-allow-control", false, "allow paired LAN mutations")
	allowed := flag.String("allowed-hosts", "", "comma-separated LAN host names")
	cert := flag.String("tls-cert", "", "TLS certificate PEM")
	key := flag.String("tls-key", "", "TLS private key PEM")
	apply := flag.String("apply-verified-update", "", "internal verified update ticket")
	updateParent := flag.Int("update-parent", 0, "internal update owner process")
	proxy := flag.Bool("trusted-proxy", false, "externally terminated TLS for non-owner LAN hosts")
	flag.Parse()
	if *apply != "" {
		return applyUpdate(*dir, *apply, *updateParent, flag.Args())
	}
	if *stop {
		return stopProfile(*dir)
	}
	fragment, err := desktop.Bookmark(*bookmark)
	if err != nil {
		return err
	}
	ip := net.ParseIP(*host)
	if ip == nil || (*host != "127.0.0.1" && *host != "::1" && *host != "0.0.0.0" && *host != "::") || *port < 0 || *port > 65535 {
		return errors.New("invalid listener address")
	}
	if (*cert == "") != (*key == "") {
		return errors.New("both --tls-cert and --tls-key are required")
	}
	var tlsConfig *tls.Config
	var pin string
	if *cert != "" {
		pair, err := tls.LoadX509KeyPair(*cert, *key)
		if err != nil {
			return fmt.Errorf("TLS configuration: %w", err)
		}
		digest := sha256.Sum256(pair.Certificate[0])
		pin = hex.EncodeToString(digest[:])
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
	}
	profile, err := store.OpenProfile(*dir)
	if errors.Is(err, store.ErrLocked) {
		i, readErr := readInstance(*dir)
		if readErr == nil && verifyInstance(controlClient(i), i) {
			if !*noBrowser {
				openBrowser(i.address() + fragment)
				return nil
			}
		}
		return err
	}
	if err != nil {
		return err
	}
	defer profile.Close()
	serverLog, err := openLog(profile.Dir)
	if err != nil {
		return err
	}
	defer serverLog.Close()
	logger := log.New(serverLog, "", log.Ldate|log.Ltime|log.LUTC)
	var listener net.Listener
	cfg := listenConfig()
	attempts := 1
	if *port != 0 {
		attempts = 21
	}
	for n := 0; n < attempts && *port+n <= 65535; n++ {
		listener, err = cfg.Listen(context.Background(), "tcp", net.JoinHostPort(*host, strconv.Itoa(*port+n)))
		if err == nil {
			break
		}
		if !addressInUse(err) {
			return err
		}
	}
	if err != nil {
		return err
	}
	defer listener.Close()
	i := instance{ID: store.ID(), PID: os.Getpid(), Host: *host, Port: listener.Addr().(*net.TCPAddr).Port, Build: buildinfo.BuildTime,
		Token: store.ID(), TLS: tlsConfig != nil, Certificate: pin}
	ctx, shutdown := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer shutdown()
	localURL := i.address()
	// The job runner uses an authenticated in-process loopback-only HTTP listener
	// when the public listener has its own certificate or a LAN gateway.
	local, localErr := net.Listen("tcp", "127.0.0.1:0")
	if localErr != nil {
		return localErr
	}
	defer local.Close()
	jobURL := "http://" + local.Addr().String()
	token := *lanToken
	if token == "" {
		token = store.ID()
	}
	serverConfig, err := configureSmoke(server.Config{DataDir: profile.Dir, InstanceID: i.ID, ControlToken: i.Token, LANToken: token, LocalURL: jobURL,
		LAN: ip.IsUnspecified(), LanNoAuth: *noAuth, LanControl: *lanControl, Secure: *proxy || i.TLS, AutoExit: !*noExit,
		PublicURL: localURL, OpenConsole: func() { openBrowser(localURL) }, AllowedHosts: strings.Split(*allowed, ","), Shutdown: shutdown, Logger: logger, ApplyUpdate: func(id string) error { return launchUpdater(profile.Dir, id) }}, *port, *noBrowser, *noExit)
	if err != nil {
		return err
	}
	s, err := server.New(serverConfig, web.FS())
	if err != nil {
		return err
	}
	defer s.Close()
	public := &http.Server{Handler: s, ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 75 * time.Second, MaxHeaderBytes: 64 << 10, TLSConfig: tlsConfig}
	internal := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/proxy/media/") && !strings.HasPrefix(r.URL.Path, "/api/v1/proxy/hls/") {
			http.NotFound(w, r)
			return
		}
		s.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	go internal.Serve(local)
	defer internal.Close()
	done := make(chan error, 1)
	go func() {
		if i.TLS {
			done <- public.ServeTLS(listener, "", "")
		} else {
			done <- public.Serve(listener)
		}
	}()
	instancePath := filepath.Join(profile.Dir, "instance.json")
	if err := store.Atomic(instancePath, i); err != nil {
		public.Close()
		return err
	}
	defer os.Remove(instancePath)
	fmt.Println("EchoCast", localURL)
	logger.Print("service_started")
	if ip.IsUnspecified() {
		if *noAuth {
			fmt.Fprintln(os.Stderr, "WARNING: unpaired LAN access is enabled")
		}
		printPairing(i, token, *proxy)
	}
	if !*noBrowser {
		openBrowser(localURL + fragment)
	}
	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-done:
	}
	public.Close()
	s.Close()
	internal.Close()
	logger.Print("service_stopped")
	if errors.Is(serveErr, http.ErrServerClosed) {
		return nil
	}
	return serveErr
}
func printPairing(i instance, token string, proxy bool) {
	addresses, _ := net.InterfaceAddrs()
	for _, address := range addresses {
		ip, _, err := net.ParseCIDR(address.String())
		if err != nil || !ip.IsPrivate() || ip.IsLoopback() || ip.To4() == nil {
			continue
		}
		scheme := "http"
		if i.TLS || proxy {
			scheme = "https"
		}
		pairing := scheme + "://" + net.JoinHostPort(ip.String(), strconv.Itoa(i.Port)) + "/#pair=" + url.QueryEscape(token)
		fmt.Println("LAN pairing", pairing)
		if qr, err := qrcode.New(pairing, qrcode.Medium); err == nil {
			fmt.Print(qr.ToSmallString(false))
		}
		return
	}
	fmt.Println("LAN pairing token", token)
}
