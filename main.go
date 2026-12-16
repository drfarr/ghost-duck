// Command ghost-duck is an anonymous, text-only chat with a random stranger,
// in your terminal.
//
//	ghost-duck chat [--region eu] [--linger 90s] [--server URL]
//	ghost-duck regions
//	ghost-duck serve [--addr :7777]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/drfarr/ghost-duck/internal/proto"
	"github.com/drfarr/ghost-duck/internal/server"
	"github.com/drfarr/ghost-duck/internal/tui"
)

var (
	// version is set by release builds with -ldflags "-X main.version=...".
	version = "dev"
	// defaultServer is the public relay. Override with --server or GHOSTDUCK_SERVER.
	defaultServer = "wss://ghost-duck.fly.dev/ws"
)

const usage = `ghost duck: anonymous text chat with a random stranger.

Usage:
  ghost-duck chat [flags]      start chatting (the default command)
  ghost-duck regions [flags]   list regions and how many people are in each
  ghost-duck serve [flags]     run your own relay
  ghost-duck version

Run "ghost-duck <command> -h" for a command's flags.
`

func main() {
	args := os.Args[1:]
	cmd := "chat"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}

	var err error
	switch cmd {
	case "chat":
		err = chat(args)
	case "regions":
		err = regions(args)
	case "serve":
		err = serve(args)
	case "version":
		info, _ := debug.ReadBuildInfo()
		fmt.Println("ghost-duck", buildVersion(version, info))
	case "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ghost-duck:", err)
		os.Exit(1)
	}
}

func chat(args []string) error {
	fs := flag.NewFlagSet("chat", flag.ExitOnError)
	region := fs.String("region", envOr("GHOSTDUCK_REGION", proto.AnyRegion), "only meet people in this region: "+regionCodes())
	linger := fs.Duration("linger", 90*time.Second, "how long messages stay before they fade away (0 keeps them)")
	srv := fs.String("server", envOr("GHOSTDUCK_SERVER", defaultServer), "relay WebSocket URL")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), "Usage: ghost-duck chat [flags]\n\nFlags:\n")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	code, ok := proto.NormalizeRegion(*region)
	if !ok {
		return fmt.Errorf("unknown region %q; pick one of: %s", *region, regionCodes())
	}
	if *linger < 0 {
		return errors.New("--linger can't be negative")
	}
	return tui.Run(tui.Config{Server: *srv, Region: code, Linger: *linger})
}

func regions(args []string) error {
	fs := flag.NewFlagSet("regions", flag.ExitOnError)
	srv := fs.String("server", envOr("GHOSTDUCK_SERVER", defaultServer), "relay WebSocket URL")
	_ = fs.Parse(args)

	stats, statsErr := fetchStats(*srv)

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	if statsErr == nil {
		fmt.Fprintf(tw, "REGION\tNAME\tONLINE\tWAITING\n")
	} else {
		fmt.Fprintf(tw, "REGION\tNAME\n")
	}
	for _, r := range proto.Regions {
		if statsErr == nil {
			fmt.Fprintf(tw, "%s\t%s\t%d\t%d\n", r.Code, r.Name, stats.Regions[r.Code], stats.Waiting[r.Code])
		} else {
			fmt.Fprintf(tw, "%s\t%s\n", r.Code, r.Name)
		}
	}
	_ = tw.Flush()

	if statsErr != nil {
		fmt.Fprintf(os.Stderr, "\n(couldn't get live counts: %v)\n", statsErr)
	} else {
		fmt.Printf("\n%d online. \"any\" matches with every region.\n", stats.Online)
	}
	fmt.Println("Chat with: ghost-duck chat --region <region>")
	return nil
}

func fetchStats(wsURL string) (server.Stats, error) {
	var s server.Stats
	u, err := url.Parse(wsURL)
	if err != nil {
		return s, err
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	}
	u.Path = strings.TrimSuffix(u.Path, "/ws") + "/stats"

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(u.String())
	if err != nil {
		return s, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return s, fmt.Errorf("relay answered %s", resp.Status)
	}
	return s, json.NewDecoder(resp.Body).Decode(&s)
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", defaultAddr(), "address to listen on (also GHOSTDUCK_ADDR or PORT)")
	origins := fs.String("origins", os.Getenv("GHOSTDUCK_ORIGINS"),
		"comma-separated web origins allowed to connect from a browser, like example.com or localhost:* (default "+strings.Join(server.DefaultOrigins, ",")+")")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return server.ListenAndServe(ctx, *addr, splitList(*origins))
}

func defaultAddr() string {
	if a := os.Getenv("GHOSTDUCK_ADDR"); a != "" {
		return a
	}
	if p := os.Getenv("PORT"); p != "" {
		return ":" + p
	}
	return ":7777"
}

func regionCodes() string {
	codes := make([]string, len(proto.Regions))
	for i, r := range proto.Regions {
		codes[i] = r.Code
	}
	return strings.Join(codes, ", ")
}

// splitList splits a comma-separated flag value, dropping blanks.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// buildVersion picks the best version string: the one a release build
// stamped in, else the module version "go install pkg@v1.2.3" records,
// else the commit a local build came from.
func buildVersion(stamped string, info *debug.BuildInfo) string {
	if stamped != "dev" && stamped != "" {
		return stamped
	}
	if info == nil {
		return "dev"
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	var rev, dirty string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "-dirty"
			}
		}
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if rev == "" {
		return "dev"
	}
	return "dev (" + rev + dirty + ")"
}
