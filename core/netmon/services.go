package netmon

type svcKey struct {
	proto string
	port  uint16
}

var services = map[svcKey]string{
	{"tcp", 21}: "FTP", {"tcp", 22}: "SSH", {"tcp", 25}: "SMTP",
	{"tcp", 53}: "DNS", {"udp", 53}: "DNS", {"udp", 67}: "DHCP", {"udp", 68}: "DHCP",
	{"tcp", 80}: "HTTP", {"tcp", 110}: "POP3", {"udp", 123}: "NTP", {"tcp", 143}: "IMAP",
	{"tcp", 443}: "HTTPS", {"udp", 443}: "QUIC", {"tcp", 465}: "SMTPS", {"tcp", 548}: "AFP",
	{"tcp", 587}: "Mail submission", {"tcp", 631}: "IPP", {"tcp", 853}: "DNS over TLS",
	{"tcp", 993}: "IMAPS", {"tcp", 995}: "POP3S", {"tcp", 5222}: "XMPP", {"tcp", 5223}: "Apple Push",
	{"udp", 5353}: "mDNS", {"tcp", 8080}: "HTTP alternate", {"tcp", 8443}: "HTTPS alternate",
}

// ServiceName gives a short name for a well-known port, or "" when there is
// none. proto is "tcp" or "udp".
func ServiceName(proto string, port uint16) string {
	if port >= 3478 && port <= 3497 {
		return "FaceTime"
	}
	return services[svcKey{proto, port}]
}
