// Package perms reads which app holds which permission. It reads the privacy
// databases of macOS, a few other lists and the startup items, and it never
// changes any of them itself: a reset (reset.go) asks `tccutil`. Where a source cannot be read, the answer is "unknown"
// with the reason, never "none".
package perms

import "strings"

// Service is one privacy service the engine knows by name.
type Service struct {
	// Short is the name `tccutil` takes, without the kTCCService prefix.
	Short string
	// Key is the name as the privacy database stores it.
	Key string
	// Plain is the name the window shows.
	Plain string
	// Group says which line of System Settings the service belongs to, in
	// words. Several services may share one.
	Group string
	// Pane is the key of the page of System Settings that holds the service,
	// one of the words below. It is empty when no page of its own was found: the
	// Privacy and Security page is opened then, see PaneKey. The engine never
	// sends a URL; the window maps a key to its own fixed address.
	Pane string
	// Documented is true when the name is on Apple's page about tccutil.
	// Preen resets only a documented service.
	Documented bool
	// Where says which database holds the service on the reference Mac:
	// WherePerson, WhereSystem or WhereEither. It is a note for the reader and
	// never decides which database is read.
	Where string
}

// Where values.
const (
	WherePerson = "person"
	WhereSystem = "system"
	WhereEither = "either"
)

// Pane keys of the pages that are not privacy services. PanePrivacy is the
// Privacy and Security page, the fallback of every key.
const (
	PanePrivacy       = "privacy"
	PaneLocation      = "location"
	PaneNotifications = "notifications"
	PaneLoginItems    = "login-items"
	PaneLocalNetwork  = "local-network"
	PaneVPN           = "vpn"
	PaneExtensions    = "extensions"
	PaneProfiles      = "profiles"
	PaneAppManagement = "app-management"
)

// PaneKey is the pane of the service, or PanePrivacy when it has none.
func (s Service) PaneKey() string {
	if s.Pane == "" {
		return PanePrivacy
	}
	return s.Pane
}

// KeyPrefix starts every service name in the privacy database.
const KeyPrefix = "kTCCService"

// svc builds one table entry with the usual prefix.
func svc(short, plain, group, pane, where string, documented bool) Service {
	return Service{Short: short, Key: KeyPrefix + short, Plain: plain, Group: group, Pane: pane, Documented: documented, Where: where}
}

// services is the table of services. A service that is not here is shown by
// its raw name with "not described" and is never reset.
//
// Documented follows Apple's page "Resetting access to protected resources in
// macOS". tccutil takes the Short name. Two services are listed but not
// resettable: Willow (Home) and PersonalVoice, because the page names them
// HomeKit and VoiceBanking, which differ from the name the database stores,
// and this table has no separate reset name. ContactsFull and ContactsLimited
// are database names only: tccutil resets Contacts through AddressBook.
var services = []Service{
	svc("Camera", "Camera", "Camera", "camera", WherePerson, true),
	svc("Microphone", "Microphone", "Microphone", "microphone", WherePerson, true),
	svc("ScreenCapture", "Screen recording", "Screen and system audio recording", "screen-recording", WhereSystem, true),
	svc("AudioCapture", "System audio recording", "Screen and system audio recording", "system-audio", WherePerson, true),
	svc("Accessibility", "Accessibility", "Accessibility", "accessibility", WhereSystem, true),
	svc("ListenEvent", "Input Monitoring", "Input Monitoring", "", WhereSystem, true),
	svc("PostEvent", "Send keystrokes", "Accessibility", "accessibility", WhereSystem, true),
	svc("SystemPolicyAllFiles", "Full Disk Access", "Full Disk Access", "full-disk-access", WhereSystem, true),
	svc("DeveloperTool", "Developer Tools", "Developer Tools", "developer-tools", WhereSystem, true),
	svc("SystemPolicyAppBundles", "App Management", "App Management", PaneAppManagement, WhereEither, true),
	svc("SystemPolicyAppData", "Data of other apps", "Data of other apps", "app-data", WhereEither, true),
	svc("SystemPolicyDesktopFolder", "Desktop folder", "Files and Folders", "files-and-folders", WherePerson, true),
	svc("SystemPolicyDocumentsFolder", "Documents folder", "Files and Folders", "files-and-folders", WherePerson, true),
	svc("SystemPolicyDownloadsFolder", "Downloads folder", "Files and Folders", "files-and-folders", WherePerson, true),
	svc("SystemPolicyNetworkVolumes", "Network volumes", "Files and Folders", "files-and-folders", WherePerson, true),
	svc("SystemPolicyRemovableVolumes", "Removable volumes", "Files and Folders", "files-and-folders", WherePerson, true),
	svc("SystemPolicySysAdminFiles", "Administer this Mac", "Administer this Mac", "", WhereEither, true),
	svc("AppleEvents", "Automation", "Automation", "automation", WherePerson, true),
	svc("AddressBook", "Contacts", "Contacts", "", WherePerson, true),
	svc("ContactsFull", "Contacts (full)", "Contacts", "", WherePerson, false),
	svc("ContactsLimited", "Contacts (limited)", "Contacts", "", WherePerson, false),
	svc("Calendar", "Calendars", "Calendars", "calendars", WherePerson, true),
	svc("Reminders", "Reminders", "Reminders", "", WherePerson, true),
	svc("Photos", "Photos", "Photos", "photos", WherePerson, true),
	svc("PhotosAdd", "Add to Photos", "Photos", "photos", WherePerson, true),
	svc("BluetoothAlways", "Bluetooth", "Bluetooth", "", WherePerson, true),
	svc("SpeechRecognition", "Speech Recognition", "Speech Recognition", "", WherePerson, true),
	svc("MediaLibrary", "Media and Apple Music", "Media and Apple Music", "", WherePerson, true),
	svc("Motion", "Motion and fitness", "Motion and fitness", "", WherePerson, true),
	svc("FileProviderDomain", "Files of file providers", "Files of file providers", "", WherePerson, true),
	svc("FileProviderPresence", "Presence in file providers", "Files of file providers", "", WherePerson, true),
	svc("Siri", "Siri", "Siri", "", WherePerson, true),
	svc("UserTracking", "Tracking", "Tracking", "", WherePerson, true),
	svc("GameCenterFriends", "Game Center friends", "Game Center friends", "", WherePerson, true),
	svc("WebBrowserPublicKeyCredential", "Passkeys in browsers", "Passkeys", "", WherePerson, true),
	svc("ExternalCameraMedia", "External camera media", "External camera media", "", WherePerson, true),
	svc("EnergyKitGuidance", "Energy guidance", "Energy guidance", "", WherePerson, true),
	svc("Willow", "Home", "Home", "", WherePerson, false),
	svc("FocusStatus", "Focus", "Focus", "", WherePerson, true),
	svc("PersonalVoice", "Personal Voice", "Personal Voice", "", WherePerson, false),
	svc("RemoteDesktop", "Remote Desktop", "Remote Desktop", "", WhereSystem, true),
	svc("VirtualMachineNetworking", "Virtual machine networking", "Virtual machine networking", "", WhereEither, true),
}

// ServiceByKey finds a service by its name in the privacy database, for
// example "kTCCServiceCamera". The match is exact.
func ServiceByKey(key string) (Service, bool) {
	for _, s := range services {
		if s.Key == key {
			return s, true
		}
	}
	return Service{}, false
}

// ServiceByShort finds a service by the name tccutil takes, for example
// "Camera". The match is exact.
func ServiceByShort(short string) (Service, bool) {
	for _, s := range services {
		if s.Short == short {
			return s, true
		}
	}
	return Service{}, false
}

// Services returns a copy of the table.
func Services() []Service { return append([]Service(nil), services...) }

// Resettable says whether Preen may reset the service with tccutil: only a
// service of the table that is on Apple's page.
func (s Service) Resettable() bool { return s.Documented && s.Short != "" }

// PlainKey names a raw service key for display: the plain name of a known
// service, else the raw name followed by "not described". The prefix is
// dropped from nothing: an unknown key is shown as it is stored.
func PlainKey(key string) (plain string, described bool) {
	if s, ok := ServiceByKey(key); ok {
		return s.Plain, true
	}
	return key + " (not described)", false
}

// IsPrefixed says whether a key has the privacy database's prefix.
func IsPrefixed(key string) bool { return strings.HasPrefix(key, KeyPrefix) }
