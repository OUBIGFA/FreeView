//go:build windows

package update

import (
	"net/http"
	"net/url"
	"syscall"
	"unsafe"
)

var (
	winhttpDLL             = syscall.NewLazyDLL("winhttp.dll")
	kernel32UpdateDLL      = syscall.NewLazyDLL("kernel32.dll")
	pWinHttpGetIEProxy     = winhttpDLL.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	pWinHttpOpen           = winhttpDLL.NewProc("WinHttpOpen")
	pWinHttpCloseHandle    = winhttpDLL.NewProc("WinHttpCloseHandle")
	pWinHttpGetProxyForURL = winhttpDLL.NewProc("WinHttpGetProxyForUrl")
	pGlobalFree            = kernel32UpdateDLL.NewProc("GlobalFree")
)

const (
	winhttpAccessTypeNoProxy    = 1
	winhttpAutoProxyAutoDetect  = 0x00000001
	winhttpAutoProxyConfigURL   = 0x00000002
	winhttpAutoDetectDHCP       = 0x00000001
	winhttpAutoDetectDNSA       = 0x00000002
	winhttpAccessTypeNamedProxy = 3
)

type ieProxyConfig struct {
	AutoDetect    int32
	AutoConfigURL *uint16
	Proxy         *uint16
	ProxyBypass   *uint16
}

type autoProxyOptions struct {
	Flags                 uint32
	AutoDetectFlags       uint32
	AutoConfigURL         *uint16
	Reserved              uintptr
	ReservedLength        uint32
	AutoLogonIfChallenged int32
}

type winhttpProxyInfo struct {
	AccessType  uint32
	Proxy       *uint16
	ProxyBypass *uint16
}

func freeGlobal(ptr *uint16) {
	if ptr != nil {
		pGlobalFree.Call(uintptr(unsafe.Pointer(ptr)))
	}
}

func utf16PtrToString(ptr *uint16) string {
	if ptr == nil {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice(ptr, 1<<15))
}

func platformProxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	var cfg ieProxyConfig
	ok, _, _ := pWinHttpGetIEProxy.Call(uintptr(unsafe.Pointer(&cfg)))
	if ok == 0 {
		return nil, nil
	}
	defer freeGlobal(cfg.AutoConfigURL)
	defer freeGlobal(cfg.Proxy)
	defer freeGlobal(cfg.ProxyBypass)

	if cfg.Proxy != nil {
		bypass := utf16PtrToString(cfg.ProxyBypass)
		if matchesProxyBypass(bypass, req.URL) {
			return nil, nil
		}
		return parseWindowsProxyList(utf16PtrToString(cfg.Proxy), req.URL.Scheme)
	}
	if cfg.AutoDetect == 0 && cfg.AutoConfigURL == nil {
		return nil, nil
	}
	agent, _ := syscall.UTF16PtrFromString("FreeView-Updater")
	session, _, _ := pWinHttpOpen.Call(uintptr(unsafe.Pointer(agent)), winhttpAccessTypeNoProxy, 0, 0, 0)
	if session == 0 {
		return nil, nil
	}
	defer pWinHttpCloseHandle.Call(session)

	var opts autoProxyOptions
	opts.AutoLogonIfChallenged = 1
	if cfg.AutoDetect != 0 {
		opts.Flags |= winhttpAutoProxyAutoDetect
		opts.AutoDetectFlags = winhttpAutoDetectDHCP | winhttpAutoDetectDNSA
	}
	if cfg.AutoConfigURL != nil {
		opts.Flags |= winhttpAutoProxyConfigURL
		opts.AutoConfigURL = cfg.AutoConfigURL
	}
	targetURL, err := syscall.UTF16PtrFromString(req.URL.String())
	if err != nil {
		return nil, nil
	}
	var info winhttpProxyInfo
	ok, _, _ = pWinHttpGetProxyForURL.Call(session, uintptr(unsafe.Pointer(targetURL)),
		uintptr(unsafe.Pointer(&opts)), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return nil, nil
	}
	defer freeGlobal(info.Proxy)
	defer freeGlobal(info.ProxyBypass)
	if info.AccessType != winhttpAccessTypeNamedProxy || info.Proxy == nil {
		return nil, nil
	}
	if matchesProxyBypass(utf16PtrToString(info.ProxyBypass), req.URL) {
		return nil, nil
	}
	return parseWinHTTPProxyInfo(utf16PtrToString(info.Proxy), req.URL.Scheme)
}
