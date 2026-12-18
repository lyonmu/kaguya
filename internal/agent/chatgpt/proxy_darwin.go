//go:build darwin && cgo

package chatgpt

/*
#cgo LDFLAGS: -framework CoreFoundation -framework CFNetwork
#include <CFNetwork/CFNetwork.h>
#include <stdlib.h>
#include <string.h>

// Resolve manual proxies and exceptions without executing PAC scripts.
static int proxyForOrigin(const char *origin, char *host, int size, int *port) {
	CFURLRef url = CFURLCreateWithBytes(NULL, (const UInt8 *)origin, strlen(origin), kCFStringEncodingUTF8, NULL);
	if (!url) return -1;
	CFDictionaryRef settings = CFNetworkCopySystemProxySettings();
	CFArrayRef list = settings ? CFNetworkCopyProxiesForURL(url, settings) : NULL;
	CFRelease(url);
	if (settings) CFRelease(settings);
	if (!list) return -1;
	int kind = 0;
	if (CFArrayGetCount(list)) {
		CFDictionaryRef proxy = CFArrayGetValueAtIndex(list, 0);
		CFStringRef type = CFDictionaryGetValue(proxy, kCFProxyTypeKey);
		if (type && (CFEqual(type, kCFProxyTypeHTTPS) || CFEqual(type, kCFProxyTypeHTTP))) kind = 1;
		if (type && CFEqual(type, kCFProxyTypeSOCKS)) kind = 2;
		if (kind) {
			CFStringRef name = CFDictionaryGetValue(proxy, kCFProxyHostNameKey);
			CFNumberRef number = CFDictionaryGetValue(proxy, kCFProxyPortNumberKey);
			if (!name || !CFStringGetCString(name, host, size, kCFStringEncodingUTF8) ||
			    !number || !CFNumberGetValue(number, kCFNumberIntType, port)) kind = -1;
		}
	}
	CFRelease(list);
	return kind;
}
*/
import "C"

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"unsafe"

	"golang.org/x/net/http/httpproxy"
)

func configureProxy(t *http.Transport) {
	t.Proxy = func(r *http.Request) (*url.URL, error) {
		return resolveProxy(r.URL, systemProxy)
	}
}

func resolveProxy(target *url.URL, lookup func(string) (string, error)) (*url.URL, error) {
	cfg := httpproxy.FromEnvironment()
	if target.Scheme == "https" && cfg.HTTPSProxy == "" {
		// Read the current network settings for each request. Preserve NO_PROXY
		// even when the proxy came from macOS instead of HTTPS_PROXY.
		proxy, err := lookup("https://" + target.Host)
		if err != nil {
			return nil, err
		}
		cfg.HTTPSProxy = proxy
	}
	return cfg.ProxyFunc()(target)
}

func systemProxy(origin string) (string, error) {
	raw := C.CString(origin)
	defer C.free(unsafe.Pointer(raw))
	var host [1024]C.char
	var port C.int
	kind := C.proxyForOrigin(raw, &host[0], C.int(len(host)), &port)
	if kind == 0 {
		return "", nil
	}
	if kind < 0 || host[0] == 0 || port < 1 || port > 65535 {
		return "", errors.New("无法读取 macOS 系统代理")
	}
	// kCFProxyTypeHTTPS is an HTTP CONNECT tunnel for an HTTPS target.
	scheme := "http"
	if kind == 2 {
		scheme = "socks5"
	}
	proxy := url.URL{Scheme: scheme, Host: net.JoinHostPort(C.GoString(&host[0]), strconv.Itoa(int(port)))}
	return proxy.String(), nil
}
