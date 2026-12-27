package updates

/*
#cgo LDFLAGS: -framework CFNetwork -framework CoreFoundation
#include <CFNetwork/CFNetwork.h>

static int preen_on(CFDictionaryRef settings, CFStringRef key) {
	CFTypeRef v = CFDictionaryGetValue(settings, key);
	int on = 0;
	return v != NULL && CFGetTypeID(v) == CFNumberGetTypeID() &&
		CFNumberGetValue((CFNumberRef)v, kCFNumberIntType, &on) && on != 0;
}

// Settings that cannot be read count as a proxy.
static int preen_proxy(void) {
	CFDictionaryRef s = CFNetworkCopySystemProxySettings();
	if (s == NULL) {
		return 1;
	}
	int on = preen_on(s, kCFNetworkProxiesHTTPSEnable) || preen_on(s, kCFNetworkProxiesSOCKSEnable) ||
		preen_on(s, kCFNetworkProxiesProxyAutoConfigEnable) || preen_on(s, kCFNetworkProxiesProxyAutoDiscoveryEnable);
	CFRelease(s);
	return on;
}
*/
import "C"

// systemProxy says whether the system's settings name a proxy for HTTPS: one
// for HTTPS or SOCKS, an automatic configuration or automatic discovery. It
// reads the settings only.
func systemProxy() bool { return C.preen_proxy() != 0 }
