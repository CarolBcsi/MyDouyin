// Command opendy calls the Douyin App API and prints JSON.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/margbug01/opendy/adapters"
	"github.com/margbug01/opendy/sdk"
	"github.com/margbug01/opendy/sdk/model"
)

const usage = `usage: opendy [flags] <command> [argument]

commands:
  feed             recommended feed (-pages N)
  detail ID        one post
  comments ID      comments of a post
  related ID       posts related to a post
  profile SEC_UID  a user's profile
  posts SEC_UID    a user's posts (needs -signer)
  search WORDS     general search (needs login)
  self             the logged-in user
  played ID        report a finished play of a post
  skip ID          report that a post was swiped away
  dislike ID       "not interested"
  device           the registered device id

Login cookies are read from OPENDY_COOKIE, the signer token from OPENDY_SIGNER_TOKEN.

flags:
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "opendy:", err)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("opendy", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage); fs.PrintDefaults() }
	profile := fs.String("profile", defaultProfile(), "device profile file")
	signer := fs.String("signer", os.Getenv("OPENDY_SIGNER"), "opendy-signer URL")
	pages := fs.Int("pages", 1, "feed pages to load")
	verbose := fs.Bool("v", false, "log requests to stderr")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cmd, arg := fs.Arg(0), fs.Arg(1)
	if cmd == "" {
		fs.Usage()
		return flag.ErrHelp
	}

	opts := sdk.Options{SignerURL: *signer, SignerToken: os.Getenv("OPENDY_SIGNER_TOKEN"), RetryAttempts: 2}
	if *verbose {
		opts.Logger = log.New(stderr, "", log.Ltime)
	}
	c, err := adapters.NewClient(*profile, opts)
	if err != nil {
		return err
	}
	if cookie := os.Getenv("OPENDY_COOKIE"); cookie != "" {
		if err := c.SetSession(sdk.SessionFromCookies(sdk.ParseCookieHeader(cookie), "")); err != nil {
			return err
		}
	}

	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	show := func(v any, err error) error {
		if err != nil {
			return err
		}
		return enc.Encode(v)
	}
	switch cmd {
	case "feed":
		session := c.NewFeedSession()
		for range *pages {
			if err := show(session.Next(ctx)); err != nil {
				return err
			}
		}
		return nil
	case "detail":
		return show(c.VideoDetail(ctx, arg))
	case "comments":
		return show(c.Comments(ctx, arg, 0, 0))
	case "related":
		return show(c.RelatedFeed(ctx, arg, 0, 0))
	case "profile":
		return show(c.UserProfile(ctx, arg))
	case "posts":
		return show(c.UserPosts(ctx, arg, 0, 0))
	case "search":
		return show(c.Search(ctx, arg, 0, 0))
	case "self":
		return show(c.CheckSession(ctx))
	case "played":
		return c.ReportStats(ctx, model.StatsReport{ItemID: arg})
	case "skip":
		return c.ReportSkip(ctx, arg)
	case "dislike":
		return c.Dislike(ctx, model.DislikeOption{AwemeID: arg})
	case "device":
		p, err := c.Profile(ctx)
		if err != nil {
			return err
		}
		return show(map[string]string{"device_id": p.DeviceID, "install_id": p.InstallID}, nil)
	}
	fs.Usage()
	return fmt.Errorf("unknown command %q", cmd)
}

func defaultProfile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "opendy", "device.json")
}
