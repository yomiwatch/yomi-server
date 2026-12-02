package main

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/config"
	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/httpapi"
)

// resolveAddressMode returns the address mode to start with. With
// YOMI_CUSTOM_URL (env) it is always custom. Otherwise the address_mode
// setting; when that is missing (a fresh install or an upgrade from
// before address modes) it is derived and stored: custom when a valid
// custom URL is stored (such servers were registered with Connect too;
// a rejected one never took effect, so it does not count), connect when
// the server is registered with Yomi Connect, otherwise unset.
func resolveAddressMode(ctx context.Context, d *sql.DB, configDir, env string) (string, error) {
	if env != "" {
		return httpapi.AddressCustom, nil
	}
	var stored, customURL string
	err := d.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'address_mode'`).Scan(&stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read setting address_mode: %w", err)
	}
	switch stored {
	case httpapi.AddressUnset, httpapi.AddressConnect, httpapi.AddressCustom:
		return stored, nil
	}
	err = d.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'custom_url'`).Scan(&customURL)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read setting custom_url: %w", err)
	}
	mode := httpapi.AddressUnset
	if u := strings.TrimSpace(customURL); u != "" && protocol.ValidCustomURL(u, connect.Zone) == nil {
		mode = httpapi.AddressCustom
	} else if id, err := connect.StoredID(configDir); err != nil {
		return "", err
	} else if id != "" {
		mode = httpapi.AddressConnect
	}
	if err := storeAddressMode(ctx, d, mode); err != nil {
		return "", err
	}
	return mode, nil
}

// storeAddressMode stores mode as the address_mode setting.
func storeAddressMode(ctx context.Context, d *sql.DB, mode string) error {
	if _, err := d.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES('address_mode', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, mode); err != nil {
		return fmt.Errorf("store setting address_mode: %w", err)
	}
	return nil
}

// connectService is the part of connect.Service the address controller
// uses.
type connectService interface {
	httpapi.Connect
	StartBackground(ctx context.Context) error
	TLSConfig(ctx context.Context) (*tls.Config, error)
	Wait()
}

// addressController runs Yomi Connect for the address mode in effect and
// switches it without a restart (httpapi.AddressApplier). While the
// address is not set up nothing runs: no Connect calls, no ACME, and
// every connection is plain http. The port itself is always open (main
// owns the listener); the controller only provides the TLS configuration
// for it. It is also the API's httpapi.Connect, passing calls on to the
// running Connect service.
type addressController struct {
	ctx        context.Context // the server's: cancelling it stops everything
	cfg        config.Config
	log        *slog.Logger
	newService func(config.Config) connectService
	// onConnect runs when Connect mode starts (the Docker bridge warning).
	onConnect func()

	applyMu sync.Mutex // serialises ApplyAddress and Stop
	stopped bool       // under applyMu: Stop was called

	mu      sync.RWMutex
	svc     *serviceRun // nil while no address is set up
	lastKey string      // TMDB key of the last service, once stopped

	tls atomic.Pointer[tls.Config] // see TLS
}

// serviceRun is a running Connect service for one mode and custom URL.
type serviceRun struct {
	mode, customURL string
	svc             connectService
	cancel          context.CancelFunc
}

func newAddressController(ctx context.Context, cfg config.Config, log *slog.Logger, newService func(config.Config) connectService) *addressController {
	return &addressController{ctx: ctx, cfg: cfg, log: log, newService: newService}
}

// TLS is the TLS configuration for new connections on the port: the
// running Connect service's, nil while no address is set up or with a
// custom URL (your own proxy provides https). Switching modes changes
// what it returns without reopening the port.
func (c *addressController) TLS() *tls.Config {
	return c.tls.Load()
}

// ApplyAddress puts mode (with customURL for custom) into effect. Custom
// without a URL counts as not set up.
func (c *addressController) ApplyAddress(mode, customURL string) error {
	c.applyMu.Lock()
	defer c.applyMu.Unlock()
	if c.stopped {
		return errors.New("the server is stopping")
	}
	active := mode == httpapi.AddressConnect || (mode == httpapi.AddressCustom && customURL != "")
	if mode != httpapi.AddressCustom {
		customURL = ""
	}
	c.mu.RLock()
	cur := c.svc
	c.mu.RUnlock()
	if !active {
		c.stopLocked()
		return nil
	}
	if cur != nil && cur.mode == mode && cur.customURL == customURL {
		return nil
	}
	c.stopService()
	err := c.startService(mode, customURL)
	if err == nil {
		return nil
	}
	// A local failure (identity, database): back to the previous mode, or
	// nothing at all.
	if cur != nil {
		if rerr := c.startService(cur.mode, cur.customURL); rerr == nil {
			c.log.Warn("changing the address failed; the previous address stays", "err", err)
			return err
		}
	}
	c.stopLocked()
	return err
}

// startService starts a Connect service for mode and publishes its TLS
// configuration; c.applyMu is locked and no service runs.
func (c *addressController) startService(mode, customURL string) error {
	scfg := c.cfg
	scfg.CustomURL = customURL
	svc := c.newService(scfg)
	ctx, cancel := context.WithCancel(c.ctx)
	if err := svc.StartBackground(ctx); err != nil {
		cancel()
		return fmt.Errorf("start yomi connect: %w", err)
	}
	tlsCfg, err := svc.TLSConfig(ctx) // nil with a custom URL
	if err != nil {
		cancel()
		svc.Wait()
		return fmt.Errorf("start certificate management: %w", err)
	}
	c.tls.Store(tlsCfg)
	c.mu.Lock()
	c.svc = &serviceRun{mode: mode, customURL: customURL, svc: svc, cancel: cancel}
	c.mu.Unlock()
	if tlsCfg != nil {
		c.log.Info("https on port " + strconv.Itoa(c.cfg.Port) + "; requesting a certificate… on the first start it can take a few minutes before the TV can connect")
		if c.onConnect != nil {
			c.onConnect()
		}
	} else {
		c.log.Info("plain http behind the custom URL (your own proxy provides https)",
			"port", c.cfg.Port, "customURL", customURL)
	}
	return nil
}

// Stop stops Connect for good (at shutdown); a later ApplyAddress fails.
func (c *addressController) Stop() {
	c.applyMu.Lock()
	defer c.applyMu.Unlock()
	c.stopped = true
	c.stopLocked()
}

// Running reports whether an address is in effect (a Connect service
// runs). A failed switch that could not restore the previous mode leaves
// nothing running; GET /status then reports not set up.
func (c *addressController) Running() bool {
	return c.current() != nil
}

// stopLocked: c.applyMu is locked.
func (c *addressController) stopLocked() {
	c.tls.Store(nil)
	c.stopService()
}

// stopService stops the running Connect service and waits for it, so a
// new one never runs next to it (both could register).
func (c *addressController) stopService() {
	c.mu.Lock()
	cur := c.svc
	c.svc = nil
	c.mu.Unlock()
	if cur == nil {
		return
	}
	key := cur.svc.TMDBKey()
	cur.cancel()
	cur.svc.Wait()
	c.mu.Lock()
	if key != "" {
		c.lastKey = key
	}
	c.mu.Unlock()
}

func (c *addressController) current() connectService {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.svc == nil {
		return nil
	}
	return c.svc.svc
}

// Claim, TMDBKey, Hostname, ID and Status make the controller an
// httpapi.Connect.

func (c *addressController) Claim(ctx context.Context, code string, t auth.PairingTarget) error {
	s := c.current()
	if s == nil {
		return connect.ErrNotRegistered
	}
	return s.Claim(ctx, code, t)
}

// TMDBKey is the running service's key, or the last one known (also from
// an earlier start, see SetStoredKey).
func (c *addressController) TMDBKey() string {
	if s := c.current(); s != nil {
		return s.TMDBKey()
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastKey
}

// SetStoredKey sets the TMDB key to use while Connect does not run (the
// one stored by an earlier start).
func (c *addressController) SetStoredKey(k string) {
	c.mu.Lock()
	c.lastKey = k
	c.mu.Unlock()
}

func (c *addressController) Hostname() string {
	if s := c.current(); s != nil {
		return s.Hostname()
	}
	return ""
}

func (c *addressController) ID() string {
	if s := c.current(); s != nil {
		return s.ID()
	}
	return ""
}

func (c *addressController) Status() connect.ConnectStatus {
	if s := c.current(); s != nil {
		return s.Status()
	}
	return connect.ConnectStatus{}
}

func (c *addressController) LANHostname() string {
	if s := c.current(); s != nil {
		return s.LANHostname()
	}
	return ""
}

func (c *addressController) Internet() connect.InternetStatus {
	if s := c.current(); s != nil {
		return s.Internet()
	}
	return connect.InternetStatus{}
}

func (c *addressController) SetInternetPort(ctx context.Context, port int) error {
	s := c.current()
	if s == nil {
		return connect.ErrNotRegistered
	}
	return s.SetInternetPort(ctx, port)
}

func (c *addressController) Proof(nonce string) (string, error) {
	s := c.current()
	if s == nil {
		return "", connect.ErrNotRegistered
	}
	return s.Proof(nonce)
}

func (c *addressController) CheckReachability(ctx context.Context, port int) (connect.Reachability, error) {
	s := c.current()
	if s == nil {
		return connect.Reachability{}, connect.ErrNotRegistered
	}
	return s.CheckReachability(ctx, port)
}

// webURL is the https base address the TVs and browsers reach the server
// at: the custom URL when set, otherwise the Yomi Connect name with the
// external port while internet access is on (in.Port, the owner's
// setting, also before Connect confirmed it and across transient Connect
// failures) and the server port otherwise, without ":443"; "" while no
// address is chosen (httpapi.Config.WebURL). Only when Connect refused it
// because the line has no public IPv4 address (no_public_ip) does it stay
// on the server port: the name then cannot point outside the home.
func webURL(customURL, hostname string, port int, in connect.InternetStatus) string {
	if customURL != "" {
		return customURL
	}
	if hostname == "" {
		return ""
	}
	if in.Port > 0 && in.LastError != connect.ErrCodeNoPublicIP {
		port = in.Port
	}
	return httpsURL(hostname, port)
}

// lanURL is the address of the server on the local network,
// https://lan.<id>.yomi.direct:<port>; "" without a LAN name
// (httpapi.Config.LANURL).
func lanURL(lanHostname string, port int) string {
	if lanHostname == "" {
		return ""
	}
	return httpsURL(lanHostname, port)
}

func httpsURL(host string, port int) string {
	if port == 443 {
		return "https://" + host
	}
	return "https://" + host + ":" + strconv.Itoa(port)
}
