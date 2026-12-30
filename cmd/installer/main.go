package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sgc-novus/novus-installer/internal/preflight"
	"github.com/sgc-novus/novus-installer/internal/version"
	webserver "github.com/sgc-novus/novus-installer/internal/web"
)

const (
	defaultListenAddr = ":8080"
	preflightDeadline = time.Second
	shutdownTimeout   = 5 * time.Second
)

func main() {
	devMode := flag.Bool("dev", false, "run installer with relaxed preflight checks")
	dryRun := flag.Bool("dry-run", false, "simulate installer commands without mutating the host")
	listenAddrFlag := flag.String("listen", defaultListenAddr, "HTTP listen address for installer web UI (e.g. :8080 or 127.0.0.1:8099)")
	showVersion := flag.Bool("version", false, "print installer version and exit")
	flag.Parse()
	listenAddr := *listenAddrFlag

	if *showVersion {
		fmt.Printf("novus-installer %s\n", version.Info())
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	checkCtx, cancel := context.WithTimeout(ctx, preflightDeadline)
	defer cancel()

	result, err := preflight.Run(checkCtx, preflight.Options{DevMode: *devMode})
	if err != nil {
		// Print banner even on preflight failure — user may need --dev flag.
		token, tokenErr := generateToken()
		if tokenErr == nil {
			printBannerFallback(listenAddr, token, *devMode, *dryRun, err)
		}
		log.Fatalf("novus-installer preflight failed: %v", err)
	}

	printWarnings(result)

	token, err := generateToken()
	if err != nil {
		log.Fatalf("installer_token_generate_failed: %v", err)
	}

	server, err := webserver.New(webserver.Config{
		Address:     listenAddr,
		Token:       token,
		BaseContext: ctx,
		DevMode:     *devMode,
		DryRun:      *dryRun,
		OnComplete: func() {
			go func() {
				time.Sleep(3 * time.Second)
				stop() // trigger shutdown
			}()
		},
	})
	if err != nil {
		log.Fatalf("installer_web_init_failed: %v", err)
	}

	printBanner(listenAddr, result, token, *dryRun)

	errCh := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer shutdownCancel()
		if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.Canceled) {
			log.Fatalf("installer_web_shutdown_failed: %v", err)
		}
	case err := <-errCh:
		if err != nil {
			log.Fatalf("installer_web_failed: %v", err)
		}
	}
}

func generateToken() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}

	return hex.EncodeToString(raw), nil
}

func formatInstallerURL(hostHint string, listenAddr string, token string) string {
	addr := strings.TrimSpace(listenAddr)
	if strings.HasPrefix(addr, ":") {
		return fmt.Sprintf("http://%s%s/?token=%s", hostHint, addr, token)
	}
	return fmt.Sprintf("http://%s/?token=%s", addr, token)
}

func printBannerFallback(listenAddr string, token string, devMode bool, dryRun bool, preflightErr error) {
	hostHint := detectHostHint()
	installerURL := formatInstallerURL(hostHint, listenAddr, token)

	_, _ = fmt.Fprintf(os.Stdout, "\n")
	_, _ = fmt.Fprintf(os.Stdout, "============================================================\n")
	_, _ = fmt.Fprintf(os.Stdout, " NOVUS-OS Installer: Pre-flight FAILED\n")
	_, _ = fmt.Fprintf(os.Stdout, "============================================================\n")
	_, _ = fmt.Fprintf(os.Stdout, " Error: %v\n", preflightErr)
	if !devMode {
		_, _ = fmt.Fprintf(os.Stdout, "\n")
		_, _ = fmt.Fprintf(os.Stdout, " \033[1;33m!!!\033[0m Ports 80/443 are already in use (nginx from previous install?).\n")
		_, _ = fmt.Fprintf(os.Stdout, " \033[1;33m!!!\033[0m Retry with --dev flag to bypass port checks:\n")
		_, _ = fmt.Fprintf(os.Stdout, "\n")
		_, _ = fmt.Fprintf(os.Stdout, "   \033[1;32msudo ./novus-installer --dev\033[0m\n")
		_, _ = fmt.Fprintf(os.Stdout, "\n")
	}
	_, _ = fmt.Fprintf(os.Stdout, " Installer URL (use with --dev flag):\n")
	_, _ = fmt.Fprintf(os.Stdout, "   \033[1;36m%s\033[0m\n", installerURL)
	_, _ = fmt.Fprintf(os.Stdout, "\n")
	_, _ = fmt.Fprintf(os.Stdout, "============================================================\n")
}

func printWarnings(result *preflight.Result) {
	for _, warning := range result.Warnings {
		_, _ = fmt.Fprintf(os.Stderr, "[WARNING] %s\n", warning)
	}

}

func printBanner(listenAddr string, result *preflight.Result, token string, dryRun bool) {
	hostHint := detectHostHint()
	installerURL := formatInstallerURL(hostHint, listenAddr, token)
	preflightStatus := "Pre-flight: OK"
	executionMode := "live execution"
	osLine := result.OS.DisplayName()
	if osLine == "" {
		osLine = "unknown"
	}
	ramLine := result.TotalRAMString()
	if result.TotalRAMBytes == 0 {
		ramLine = "unknown"
	}
	portsLine := "80/tcp and 443/tcp are available"

	if result.DevMode {
		preflightStatus = "Pre-flight: DEV MODE"
		if len(result.Warnings) > 0 {
			preflightStatus = "Pre-flight: DEV MODE (warnings ignored)"
		}
		portsLine = "dev-mode override active for OS/RAM/port checks"
	}
	if dryRun {
		executionMode = "dry-run (commands are simulated)"
	}

	_, _ = fmt.Fprintf(os.Stdout, "\n")
	_, _ = fmt.Fprintf(os.Stdout, "============================================================\n")
	_, _ = fmt.Fprintf(os.Stdout, " NOVUS-OS Installer: Phase A bootstrap ready\n")
	_, _ = fmt.Fprintf(os.Stdout, "============================================================\n")
	_, _ = fmt.Fprintf(os.Stdout, " %s\n", preflightStatus)
	_, _ = fmt.Fprintf(os.Stdout, " Execution:  %s\n", executionMode)
	_, _ = fmt.Fprintf(os.Stdout, " OS:         %s\n", osLine)
	_, _ = fmt.Fprintf(os.Stdout, " RAM:        %s\n", ramLine)
	_, _ = fmt.Fprintf(os.Stdout, " Ports:      %s\n", portsLine)
	_, _ = fmt.Fprintf(os.Stdout, "\n")
	_, _ = fmt.Fprintf(os.Stdout, " NOVUS-OS Installer запущен. Для продолжения установки\n")
	_, _ = fmt.Fprintf(os.Stdout, " перейдите в браузере по ссылке:\n")
	_, _ = fmt.Fprintf(os.Stdout, " %s\n", installerURL)
	_, _ = fmt.Fprintf(os.Stdout, "\n")
	_, _ = fmt.Fprintf(os.Stdout, " Token protection is enabled for every HTTP request.\n")
	_, _ = fmt.Fprintf(os.Stdout, " Stop the installer with Ctrl+C when the session is complete.\n")
	_, _ = fmt.Fprintf(os.Stdout, "============================================================\n")
	_, _ = fmt.Fprintf(os.Stdout, "\n")
}

func detectHostHint() string {
	// Prefer the external public IP so cloud VMs (Azure, AWS, GCP) don't print
	// an unreachable private RFC1918 address in the installer URL banner.
	client := &http.Client{Timeout: 2 * time.Second}
	for _, endpoint := range []string{"https://api.ipify.org", "https://ifconfig.me/ip"} {
		resp, err := client.Get(endpoint)
		if err != nil {
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64))
		_ = resp.Body.Close()
		if readErr != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		candidate := strings.TrimSpace(string(body))
		if ip := net.ParseIP(candidate); ip != nil && ip.To4() != nil && !ip.IsPrivate() {
			return ip.String()
		}
	}

	interfaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}

	var fallback string
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}

			ip := ipNet.IP.To4()
			if ip == nil || !ip.IsGlobalUnicast() {
				continue
			}
			if !ip.IsPrivate() {
				return ip.String()
			}
			if fallback == "" {
				fallback = ip.String()
			}
		}
	}
	if fallback != "" {
		return fallback
	}

	return "127.0.0.1"
}
