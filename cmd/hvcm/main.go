package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"hvcm/internal/api"
	"hvcm/internal/azure"
	"hvcm/internal/backend"
	"hvcm/internal/hydration"
	"hvcm/internal/service"
	"hvcm/web"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address (the API has no authentication; keep it on localhost or behind a proxy)")
	mode := flag.String("backend", "powershell", "backend: powershell | mock")
	nc := flag.String("nc-uri", os.Getenv("HVCM_NC_URI"), "Network Controller REST URI, e.g. https://nc.contoso.local")
	poll := flag.Duration("poll", 3*time.Second, "refresh interval")
	rhost := flag.String("remote-host", os.Getenv("HVCM_REMOTE_HOST"), "powershell backend: run cmdlets on this jump host via Invoke-Command (e.g. OnpreDC)")
	ruser := flag.String("remote-user", os.Getenv("HVCM_REMOTE_USER"), "optional DOMAIN\\user for the jump host (password from env HVCM_REMOTE_PASSWORD)")
	cluster := flag.String("cluster", os.Getenv("HVCM_CLUSTER"), "failover cluster name to manage (default: the cluster of the machine running the cmdlets)")
	cfgPath := flag.String("config", "hvcm-config.json", "saved connection settings (cluster, jump host; no password); empty = do not save")
	cachePath := flag.String("cache", "hvcm-cache.json", "persistent snapshot cache so lists appear instantly after a restart or reconnect; empty = disabled")
	opDir := flag.String("oplog-dir", "", "operation log directory (daily JSON lines); default: logs\\ next to the exe; \"-\" = memory only")
	allow := flag.String("allow-host", "", "extra Host header names accepted (comma separated), needed when -addr is not loopback")
	tokenFlag := flag.String("token", os.Getenv("HVCM_TOKEN"), "access token; empty = generate a random one at startup")
	noAuth := flag.Bool("no-auth", false, "disable token authentication (not recommended)")
	noBrowser := flag.Bool("no-browser", false, "do not open the browser after starting")
	flag.Parse()
	token := *tokenFlag
	if *noAuth {
		token = ""
	} else if token == "" {
		rb := make([]byte, 24)
		if _, err := rand.Read(rb); err != nil {
			log.Fatal(err)
		}
		token = hex.EncodeToString(rb)
	}
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	if h, _, err := net.SplitHostPort(*addr); err == nil && h != "" {
		hosts = append(hosts, strings.ToLower(h))
	}
	for _, h := range strings.Split(*allow, ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			hosts = append(hosts, h)
		}
	}
	if *opDir == "" {
		*opDir = "logs"
		if exe, err := os.Executable(); err == nil {
			*opDir = filepath.Join(filepath.Dir(exe), "logs")
		}
	} else if *opDir == "-" {
		*opDir = ""
	}

	var b backend.Backend
	switch *mode {
	case "mock":
		b = backend.NewMock()
	case "powershell":
		ps := &backend.PowerShell{}
		c := backend.Config{RemoteHost: *rhost, RemoteUser: *ruser, NCURI: *nc, SDN: *nc != "", Cluster: *cluster}
		configured := c != backend.Config{}
		if *cfgPath != "" && !configured {
			if saved, ok, err := backend.LoadConfig(*cfgPath); err != nil {
				log.Printf("ignoring %s: %v", *cfgPath, err)
			} else if ok {
				c, configured = saved, true
			}
		}
		if err := ps.SetConfig(c, ""); err != nil {
			log.Fatal(err)
		}
		// Without flags or a saved file the UI starts first and asks for the cluster / Network Controller.
		ps.SetConfigured(configured)
		b = ps
	default:
		log.Fatalf("unknown backend %q", *mode)
	}

	svc := service.New(b, *poll)
	if cp, ok := b.(backend.Configurable); ok && *cachePath != "" {
		svc.SetPersist(*cachePath, cp.Config().CacheKey())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go svc.Run(ctx, *poll)

	azPath := ""
	if *cfgPath != "" {
		azPath = filepath.Join(filepath.Dir(*cfgPath), "azure.json")
	}
	az := azure.NewManager(azPath)
	var runner hydration.Runner = hydration.PowerShellRunner{}
	if *mode == "mock" {
		az.Mock = true
		runner = hydration.MockRunner{}
	}

	srv := &http.Server{Addr: *addr, Handler: (&api.Server{Svc: svc, Static: web.Handler(), OpLog: backend.NewOpLog(*opDir), ConfigPath: *cfgPath, Token: token, AllowedHosts: hosts,
		Az: az, Hyd: hydration.NewManager(runner)}).Handler(),
		ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sc, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = srv.Shutdown(sc)
	}()
	log.Printf("hvcm listening on http://%s (backend=%s)", *addr, *mode)
	if token != "" {
		log.Printf("open this URL in your browser: http://%s/?token=%s", *addr, token)
	}
	if h, _, err := net.SplitHostPort(*addr); err != nil || (h != "127.0.0.1" && h != "localhost" && h != "::1") {
		log.Printf("WARNING: listening on a non-loopback address; the API has no user authentication. Restrict access with a firewall or reverse proxy.")
	}
	// listen first, so the browser is only opened when this process really serves the page
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	if !*noBrowser {
		if err := openBrowser(browserURL(*addr, token)); err != nil {
			log.Printf("could not open the browser: %v", err)
		}
	}
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
