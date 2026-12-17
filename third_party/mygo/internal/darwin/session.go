//go:build darwin && !ios

package darwin

import (
	"fmt"
	"log"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo/internal/platform"
)

// Sessions (mygo.Session): a store is a WKWebsiteDataStore, which the
// configuration of each web view of the session names. window.open hands
// the opener's configuration over, and its store with it.

// dataStore holds a WKWebsiteDataStore, retained until Close.
type dataStore struct {
	store  id
	closed bool
}

var proxySymbols struct {
	once     sync.Once
	err      error
	endpoint func(*byte, *byte) uintptr
	socks    func(uintptr) uintptr
	failover func(uintptr, bool)
	match    func(uintptr, *byte)
	release  func(uintptr)
}

func loadProxySymbols() error {
	proxySymbols.once.Do(func() {
		lib := mustDlopen("/System/Library/Frameworks/Network.framework/Network")
		for _, name := range []string{"nw_endpoint_create_host", "nw_proxy_config_create_socksv5", "nw_proxy_config_set_failover_allowed", "nw_proxy_config_add_match_domain", "nw_release"} {
			if _, err := purego.Dlsym(lib, name); err != nil {
				proxySymbols.err = fmt.Errorf("macOS 14 or newer is required for a webview proxy: %w", err)
				return
			}
		}
		purego.RegisterLibFunc(&proxySymbols.endpoint, lib, "nw_endpoint_create_host")
		purego.RegisterLibFunc(&proxySymbols.socks, lib, "nw_proxy_config_create_socksv5")
		purego.RegisterLibFunc(&proxySymbols.failover, lib, "nw_proxy_config_set_failover_allowed")
		purego.RegisterLibFunc(&proxySymbols.match, lib, "nw_proxy_config_add_match_domain")
		purego.RegisterLibFunc(&proxySymbols.release, lib, "nw_release")
	})
	return proxySymbols.err
}

func (s *dataStore) SetSOCKSProxy(host, port string) error {
	if !sendBool(s.store, "respondsToSelector:", uintptr(sel("setProxyConfigurations:"))) {
		return fmt.Errorf("macOS 14 or newer is required for a webview proxy")
	}
	if err := loadProxySymbols(); err != nil {
		return err
	}
	h, p := append([]byte(host), 0), append([]byte(port), 0)
	endpoint := proxySymbols.endpoint(&h[0], &p[0])
	if endpoint == 0 {
		return fmt.Errorf("could not create SOCKS proxy endpoint")
	}
	defer proxySymbols.release(endpoint)
	// WebKit treats loopback destinations specially. Give them an explicit
	// match before the catch-all proxy so localhost resolves on the SSH host.
	loopback := proxySymbols.socks(endpoint)
	if loopback == 0 {
		return fmt.Errorf("could not create SOCKS proxy configuration")
	}
	defer proxySymbols.release(loopback)
	proxySymbols.failover(loopback, false)
	for _, domain := range []string{"localhost", "*.localhost", "127.0.0.1", "[::1]"} {
		name := append([]byte(domain), 0)
		proxySymbols.match(loopback, &name[0])
	}
	proxy := proxySymbols.socks(endpoint)
	if proxy == 0 {
		return fmt.Errorf("could not create catch-all SOCKS proxy configuration")
	}
	defer proxySymbols.release(proxy)
	proxySymbols.failover(proxy, false)
	withPool(func() {
		send(s.store, "setProxyConfigurations:", uintptr(nsArray(id(loopback), id(proxy))))
	})
	return nil
}

var inMemoryOnce sync.Once

// NewDataStore makes the store of a session: a persistent one is
// +dataStoreForIdentifier: of the session's UUID (macOS 14), kept in
// memory until the app quits on older systems, an ephemeral one
// +nonPersistentDataStore.
func (a appController) NewDataStore(opts platform.DataStoreOptions) (platform.DataStore, error) {
	s := &dataStore{}
	withPool(func() {
		cls := class("WKWebsiteDataStore")
		if !opts.Ephemeral && sendBool(cls, "respondsToSelector:", uintptr(sel("dataStoreForIdentifier:"))) {
			uuid := send(send(class("NSUUID"), "alloc"), "initWithUUIDString:", uintptr(nsString(opts.ID)))
			s.store = retain(send(cls, "dataStoreForIdentifier:", uintptr(uuid)))
			release(uuid)
			return
		}
		if !opts.Ephemeral {
			inMemoryOnce.Do(func() {
				log.Print("mygo: sessions keep their data in memory until the app quits before macOS 14")
			})
		}
		s.store = retain(send(cls, "nonPersistentDataStore"))
	})
	return s, nil
}

// Close releases the store, which its web views keep while they live.
func (s *dataStore) Close() {
	if !s.closed {
		s.closed = true
		release(s.store)
	}
}

// websiteDataStore returns the WKWebsiteDataStore of store, the default
// one for nil.
func websiteDataStore(store platform.DataStore) id {
	if s, ok := store.(*dataStore); ok {
		return s.store
	}
	return send(class("WKWebsiteDataStore"), "defaultDataStore")
}

// websiteDataTypes returns the set of WKWebsiteDataTypes of types, those
// of the system's WebKit.
func websiteDataTypes(types platform.SiteData) id {
	if types.All() {
		return send(class("WKWebsiteDataStore"), "allWebsiteDataTypes")
	}
	set := send(class("NSMutableSet"), "set")
	add := func(names ...string) {
		for _, name := range names {
			if t := constString(libWebKit, name); t != 0 {
				send(set, "addObject:", uintptr(t))
			}
		}
	}
	if types&platform.SiteDataCookies != 0 {
		add("WKWebsiteDataTypeCookies")
	}
	if types&platform.SiteDataLocalStorage != 0 {
		add("WKWebsiteDataTypeLocalStorage", "WKWebsiteDataTypeSessionStorage")
	}
	if types&platform.SiteDataIndexedDB != 0 {
		add("WKWebsiteDataTypeIndexedDBDatabases", "WKWebsiteDataTypeWebSQLDatabases")
	}
	if types&platform.SiteDataCaches != 0 {
		add("WKWebsiteDataTypeDiskCache", "WKWebsiteDataTypeMemoryCache", "WKWebsiteDataTypeOfflineWebApplicationCache", "WKWebsiteDataTypeFetchCache")
	}
	if types&platform.SiteDataServiceWorkers != 0 {
		add("WKWebsiteDataTypeServiceWorkerRegistrations")
	}
	return set
}

// removeData removes the data of types from store, whatever its age.
func (a appController) removeData(store platform.DataStore, types platform.SiteData, done func(error)) {
	withPool(func() {
		blk := newBlock(func(_ objc.Block) { a.b.runOnMain(func() { done(nil) }) })
		send(websiteDataStore(store), "removeDataOfTypes:modifiedSince:completionHandler:", uintptr(websiteDataTypes(types)), uintptr(send(class("NSDate"), "distantPast")), uintptr(blk))
		blk.Release()
	})
}
