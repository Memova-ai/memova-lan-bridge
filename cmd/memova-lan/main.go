package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Memova-ai/memova-lan-bridge/internal/client"
	"github.com/Memova-ai/memova-lan-bridge/internal/discovery"
	"github.com/Memova-ai/memova-lan-bridge/internal/keystore"
	"github.com/Memova-ai/memova-lan-bridge/internal/mcp"
	"github.com/Memova-ai/memova-lan-bridge/internal/pairui"
	"github.com/Memova-ai/memova-lan-bridge/internal/store"
	"golang.org/x/term"
)

func main() {
	global := flag.NewFlagSet("memova-lan", flag.ExitOnError)
	home := global.String("home", defaultHome(), "Local cache directory")
	profile := global.String("profile", "default", "Device profile name")
	host := global.String("host", "", "Phone IP/host override")
	port := global.Int("port", 0, "Phone port override")

	_ = global.Parse(os.Args[1:])
	args := global.Args()
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}

	cmd := args[0]
	rest := args[1:]
	profileDir := filepath.Join(*home, *profile)

	switch cmd {
	case "discover":
		fs := flag.NewFlagSet("discover", flag.ExitOnError)
		timeout := fs.Int("timeout", 3, "Discovery timeout in seconds")
		_ = fs.Parse(rest)
		svcs, err := discovery.Discover(time.Duration(*timeout) * time.Second)
		fatalIf(err)
		emitJSON(map[string]any{"services": svcs})

	case "pair", "pair-window":
		fs := flag.NewFlagSet(cmd, flag.ExitOnError)
		name := fs.String("name", defaultClientName(), "Display name for this computer")
		timeout := fs.Int("timeout", 3, "Discovery timeout in seconds")
		_ = fs.Parse(rest)
		targetHost, targetPort := *host, *port
		deviceName := "iPhone"
		if targetHost == "" || targetPort == 0 {
			svcs, err := discovery.Discover(time.Duration(*timeout) * time.Second)
			fatalIf(err)
			if len(svcs) == 0 {
				fatal(fmt.Errorf("no Memova iPhone found on local Wi-Fi; keep the pairing page open or pass --host/--port"))
			}
			var candidates []discovery.Endpoint
			byAddr := map[string]discovery.Service{}
			for _, svc := range svcs {
				ep := discovery.Endpoint{Host: svc.Host, Port: svc.Port}
				candidates = append(candidates, ep)
				byAddr[fmt.Sprintf("%s:%d", svc.Host, svc.Port)] = svc
			}
			chosen, _ := discovery.PickReachableEndpoint(candidates, 1500*time.Millisecond)
			targetHost = chosen.Host
			targetPort = chosen.Port
			if svc, ok := byAddr[fmt.Sprintf("%s:%d", targetHost, targetPort)]; ok && svc.DeviceName != "" {
				deviceName = svc.DeviceName
			}
			fmt.Fprintf(os.Stderr, "Discovered %s at %s:%d\n", deviceName, targetHost, targetPort)
		}
		var code string
		var err error
		if cmd == "pair-window" {
			code, err = pairui.PromptPairingCode(deviceName)
		} else {
			code, err = readPairingCode()
		}
		fatalIf(err)
		c := client.New(targetHost, targetPort, "", "")
		cred, err := c.Pair(code, *name)
		fatalIf(err)
		fatalIf(keystore.Save(*profile, cred))
		emitJSON(map[string]any{
			"paired":      true,
			"profile":     *profile,
			"device_id":   cred.DeviceID,
			"device_name": cred.DeviceName,
			"cert_fp":     cred.CertFP,
		})

	case "status":
		fs := flag.NewFlagSet("status", flag.ExitOnError)
		live := fs.Bool("live", false, "Probe the phone over LAN")
		_ = fs.Parse(rest)
		s, err := store.Open(profileDir)
		fatalIf(err)
		defer s.Close()
		meta, err := s.Meta()
		fatalIf(err)
		cred, credErr := keystore.Load(*profile)
		out := map[string]any{
			"profile": *profile,
			"paired":  credErr == nil,
			"cache":   meta,
		}
		if credErr == nil {
			out["device_id"] = cred.DeviceID
			out["device_name"] = cred.DeviceName
		}
		if *live {
			if credErr != nil {
				out["live_error"] = "not_paired"
			} else {
				c := makeClient(*profile, *host, *port, cred)
				st, err := c.Status()
				if err != nil {
					out["live_error"] = err.Error()
				} else {
					out["live"] = st
				}
			}
		}
		emitJSON(out)

	case "sync":
		cred, err := keystore.Load(*profile)
		fatalIf(err)
		s, err := store.Open(profileDir)
		fatalIf(err)
		defer s.Close()
		c := makeClient(*profile, *host, *port, cred)
		meta, err := c.SyncToStore(s, func(msg string) {
			fmt.Fprintln(os.Stderr, msg)
		})
		fatalIf(err)
		emitJSON(meta)

	case "search":
		fs := flag.NewFlagSet("search", flag.ExitOnError)
		kind := fs.String("kind", "", "Filter by record kind")
		day := fs.String("day", "", "Filter by archive day (YYYY-MM-DD)")
		limit := fs.Int("limit", 20, "Maximum results")
		_ = fs.Parse(rest)
		query := strings.Join(fs.Args(), " ")
		s, err := store.Open(profileDir)
		fatalIf(err)
		defer s.Close()
		recs, err := s.Search(query, *kind, *day, *limit)
		fatalIf(err)
		meta, _ := s.Meta()
		emitJSON(map[string]any{"synced_at": meta.SyncedAt, "records": recs})

	case "read":
		if len(rest) == 0 {
			fatal(fmt.Errorf("usage: memova-lan read <record-id>"))
		}
		s, err := store.Open(profileDir)
		fatalIf(err)
		defer s.Close()
		rec, err := s.ReadRecord(rest[0])
		fatalIf(err)
		if rec == nil {
			fatal(fmt.Errorf("record not found: %s", rest[0]))
		}
		meta, _ := s.Meta()
		emitJSON(map[string]any{"synced_at": meta.SyncedAt, "record": rec})

	case "assets":
		fs := flag.NewFlagSet("assets", flag.ExitOnError)
		recordingID := fs.String("recording-id", "", "Filter by recording ID")
		day := fs.String("day", "", "Filter by archive day (YYYY-MM-DD)")
		kind := fs.String("kind", "", "Filter by recording kind (hourly or phone_meeting)")
		limit := fs.Int("limit", 50, "Maximum results")
		_ = fs.Parse(rest)
		s, err := store.Open(profileDir)
		fatalIf(err)
		defer s.Close()
		assets, err := s.ListAssets(*recordingID, *day, *kind, *limit)
		fatalIf(err)
		emitJSON(map[string]any{"assets": assets})

	case "fetch-asset":
		if len(rest) == 0 {
			fatal(fmt.Errorf("usage: memova-lan fetch-asset <asset-id...>"))
		}
		s, err := store.Open(profileDir)
		fatalIf(err)
		defer s.Close()
		cred, credErr := keystore.Load(*profile)
		if credErr != nil {
			// Check offline cache before failing.
			var cached []client.AssetDownloadResult
			for _, id := range rest {
				asset, gerr := s.GetAsset(id)
				if gerr != nil || asset == nil || !asset.Downloaded {
					fatal(credErr)
				}
				cached = append(cached, client.AssetDownloadResult{
					AssetID:   asset.AssetID,
					LocalPath: asset.LocalPath,
					SHA256:    asset.SHA256,
					SizeBytes: asset.SizeBytes,
					CacheHit:  true,
				})
			}
			if len(cached) == 1 {
				emitJSON(cached[0])
			} else {
				emitJSON(map[string]any{"assets": cached})
			}
			return
		}
		c := makeClient(*profile, *host, *port, cred)
		if len(rest) == 1 {
			res, err := c.FetchAsset(s, rest[0], func(msg string) {
				fmt.Fprintln(os.Stderr, msg)
			})
			fatalIf(err)
			emitJSON(res)
			return
		}
		results, err := c.FetchAssets(s, rest, func(msg string) {
			fmt.Fprintln(os.Stderr, msg)
		})
		fatalIf(err)
		emitJSON(map[string]any{"assets": results})

	case "clear-audio":
		s, err := store.Open(profileDir)
		fatalIf(err)
		defer s.Close()
		removed, freed, err := s.ClearDownloadedAudio()
		fatalIf(err)
		emitJSON(map[string]any{
			"cleared":       true,
			"removed_files": removed,
			"freed_bytes":   freed,
		})

	case "mcp":
		s, err := store.Open(profileDir)
		fatalIf(err)
		defer s.Close()
		fatalIf(mcp.ServeStdio(mcp.Config{
			Profile: *profile,
			Store:   s,
			Host:    *host,
			Port:    *port,
		}, os.Stdin, os.Stdout))

	default:
		usage()
		os.Exit(2)
	}
}

func makeClient(profile, host string, port int, cred keystore.Credential) *client.Client {
	resolvedHost, resolvedPort, updated := discovery.ResolveEndpoint(host, port, cred)
	if updated {
		cred.LastHost = resolvedHost
		cred.LastPort = resolvedPort
		_ = keystore.Save(profile, cred)
	}
	return client.New(resolvedHost, resolvedPort, cred.CertFP, cred.ClientToken)
}

func readPairingCode() (string, error) {
	// Isolated automated test hook (never a CLI flag).
	if testCode := os.Getenv("MEMOVA_LAN_TEST_PAIRING_CODE"); testCode != "" {
		return testCode, nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", fmt.Errorf("pairing requires an interactive local terminal so the pairing code never enters chat or logs")
	}
	fmt.Fprint(os.Stderr, "Enter 8-character pairing code from iPhone: ")
	raw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	code := strings.TrimSpace(string(raw))
	if code == "" {
		return "", fmt.Errorf("empty pairing code")
	}
	return code, nil
}

func defaultHome() string {
	if runtime.GOOS == "windows" {
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			return filepath.Join(base, "MemovaLan")
		}
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ".memova-lan"
	}
	return filepath.Join(h, "Library", "Application Support", "MemovaLan")
}

func defaultClientName() string {
	if host, err := os.Hostname(); err == nil && host != "" {
		return host
	}
	return "Desktop"
}

func emitJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func fatalIf(err error) {
	if err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	enc := json.NewEncoder(os.Stderr)
	_ = enc.Encode(map[string]string{"error": err.Error()})
	os.Exit(1)
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: memova-lan [--home dir] [--profile name] [--host ip] [--port p] <discover|pair|pair-window|status|sync|search|read|assets|fetch-asset|clear-audio|mcp>")
}
