package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/chiezkeik/frads/internal/config"
	"github.com/chiezkeik/frads/internal/remnawave"
	"github.com/chiezkeik/frads/internal/tui"
)

var version = "v0.1.0"

func main() {
	defaultPath, err := config.DefaultPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "frads: %v\n", err)
		os.Exit(1)
	}

	cfgPath := flag.String("config", defaultPath, "path to frads.yml configuration file")
	initCfg := flag.Bool("init-config", false, "write a starter frads.yml config file if missing and exit")
	checkCfg := flag.Bool("check", false, "validate frads.yml, SSH keys, and Remnawave API access, then exit")
	showVer := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVer {
		fmt.Printf("frads %s\n", version)
		return
	}

	if *initCfg {
		if _, err := os.Stat(*cfgPath); err == nil {
			fmt.Printf("Config already exists at %s\n", *cfgPath)
			return
		}
		starter := config.DefaultConfig()
		if err := config.Save(*cfgPath, &starter); err != nil {
			fmt.Fprintf(os.Stderr, "frads: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Wrote starter config to %s (chmod 600). Edit panel.url and panel.api_token before deploying.\n", *cfgPath)
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			starter := config.DefaultConfig()
			if saveErr := config.Save(*cfgPath, &starter); saveErr != nil {
				fmt.Fprintf(os.Stderr, "frads: config not found and failed to create starter: %v\n", saveErr)
				os.Exit(1)
			}
			fmt.Fprintf(os.Stderr, "Created starter config at %s (chmod 600).\nFill in panel.url, panel.api_token, and node.ssh_keys, then re-run frads.\n", *cfgPath)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "frads: %v\n", err)
		os.Exit(1)
	}

	if *checkCfg {
		if err := runCheck(cfg, *cfgPath); err != nil {
			fmt.Fprintf(os.Stderr, "frads check failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	p := tea.NewProgram(tui.New(cfg, *cfgPath, version))
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "frads: %v\n", err)
		os.Exit(1)
	}
}

func runCheck(cfg *config.Config, cfgPath string) error {
	if err := cfg.ValidatePanel(); err != nil {
		return err
	}
	panelIP, err := cfg.ResolvePanelPublicIP()
	if err != nil {
		return err
	}
	keys, err := cfg.ResolveSSHKeys()
	if err != nil {
		return err
	}
	pkgs, err := cfg.ValidExtraPackages()
	if err != nil {
		return err
	}
	keepPorts, err := config.ValidatePorts(cfg.Node.KeepPorts)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rw := remnawave.NewClient(cfg.Panel.URL, cfg.Panel.APIToken)
	nodes, err := rw.ListNodes(ctx)
	if err != nil {
		return fmt.Errorf("panel API: %w", err)
	}
	fmt.Printf("Config:         %s (OK)\n", cfgPath)
	fmt.Printf("Panel URL:      %s\n", cfg.Panel.URL)
	fmt.Printf("Panel Whitelist:%s\n", " "+panelIP)
	fmt.Printf("Panel Nodes:    %d\n", len(nodes))
	fmt.Printf("SSH Keys:       %d valid key(s)\n", len(keys))
	fmt.Printf("Extra Packages: %v\n", pkgs)
	fmt.Printf("Keep UFW Ports: %v (enable_ufw=%v, preserve_open_ports=%v)\n", keepPorts, cfg.Node.Defaults.EnableUFW, cfg.Node.Defaults.PreserveOpenPorts)
	return nil
}
