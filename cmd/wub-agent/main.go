// Command wub-agent runs on the computer where phones are plugged in. It finds
// Android phones (adb) and iPhones (Apple's usbmuxd), on the cable or on the
// Wi-Fi, and shows them live in the WebUniversalBackup web app.
//
//	wub-agent setup   # asks for the server address and an API token, once
//	wub-agent         # runs; leave it open, or start it at login
//	wub-agent scan    # prints what it sees, without sending anything
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/agent"
	"github.com/giorey01/webuniversalbackup/internal/android"
	"github.com/giorey01/webuniversalbackup/internal/iphone"
)

var version = "dev"

type config struct {
	Server string `json:"server"`
	Token  string `json:"token"`
	ADB    string `json:"adb,omitempty"`
}

func configPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "wub-agent", "config.json"), nil
}

func loadConfig() (config, error) {
	var c config
	p, err := configPath()
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

func saveConfig(c config) (string, error) {
	p, err := configPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return p, os.WriteFile(p, b, 0o600)
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cmd := "run"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	server := fs.String("server", os.Getenv("WUB_SERVER"), "server address, e.g. https://phones.example.com")
	token := fs.String("token", "", "API token (better: run setup, or set WUB_TOKEN)")
	adbBin := fs.String("adb", "", "path of adb (default: adb on PATH, or the one in config)")
	_ = fs.Parse(args)

	c, _ := loadConfig()
	if *server != "" {
		c.Server = *server
	}
	if t := os.Getenv("WUB_TOKEN"); t != "" {
		c.Token = t
	}
	if *token != "" {
		c.Token = *token
	}
	if *adbBin != "" {
		c.ADB = *adbBin
	}
	if c.ADB == "" {
		c.ADB = "adb"
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	adb := &android.ADB{Bin: c.ADB}
	a := &agent.Agent{Server: c.Server, Token: c.Token, Reporter: hostname(), ADB: adb, IPhones: &iphone.Scanner{},
		HTTP: &http.Client{Timeout: 15 * time.Second}, Log: log}

	switch cmd {
	case "setup":
		if err := setup(ctx, c, a); err != nil {
			fmt.Fprintln(os.Stderr, "Errore:", err)
			os.Exit(1)
		}
	case "scan":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		var out []agent.SightingJSON
		for _, s := range a.Scan(ctx) {
			out = append(out, agent.ToJSON(s))
		}
		_ = enc.Encode(out)
	case "run":
		if c.Server == "" || c.Token == "" {
			fmt.Fprintln(os.Stderr, "Prima esegui: wub-agent setup")
			os.Exit(2)
		}
		log.Info("wub-agent started", "version", version, "server", c.Server, "computer", a.Reporter)
		if err := a.Run(ctx); err != nil {
			log.Error(err.Error())
			os.Exit(1)
		}
	case "version":
		fmt.Println(version)
	default:
		fmt.Fprintln(os.Stderr, "uso: wub-agent [setup|run|scan|version] [-server URL] [-adb PATH]")
		os.Exit(2)
	}
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "PC"
	}
	if len(h) > 64 {
		h = h[:64]
	}
	return h
}

func setup(ctx context.Context, c config, a *agent.Agent) error {
	in := bufio.NewReader(os.Stdin)
	ask := func(q, def string) string {
		if def != "" {
			fmt.Printf("%s [%s]: ", q, def)
		} else {
			fmt.Printf("%s: ", q)
		}
		s, _ := in.ReadString('\n')
		if s = strings.TrimSpace(s); s == "" {
			return def
		}
		return s
	}
	c.Server = strings.TrimRight(ask("Indirizzo del server", c.Server), "/")
	fmt.Println("Crea un token nella web app (Impostazioni > Account e sicurezza > Token API) e incollalo qui.")
	masked := ""
	if c.Token != "" {
		masked = "già salvato"
	}
	if t := ask("Token API", masked); t != masked {
		c.Token = t
	}
	if c.Server == "" || c.Token == "" {
		return errors.New("servono indirizzo e token")
	}
	a.Server, a.Token = c.Server, c.Token
	if err := a.Send(ctx, nil); err != nil {
		return fmt.Errorf("il server non accetta il token: %w", err)
	}
	p, err := saveConfig(c)
	if err != nil {
		return err
	}
	fmt.Println("Fatto. Configurazione salvata in", p)
	fmt.Println("Ora avvia: wub-agent")
	return nil
}
