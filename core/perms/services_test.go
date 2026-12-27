package perms

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestServiceTableIsConsistent(t *testing.T) {
	keys := map[string]bool{}
	for _, s := range Services() {
		if s.Short == "" || s.Plain == "" || s.Group == "" {
			t.Errorf("%+v: a name is empty", s)
		}
		if s.Key != KeyPrefix+s.Short {
			t.Errorf("%s: key %q does not match the short name", s.Short, s.Key)
		}
		if keys[s.Key] {
			t.Errorf("%s appears twice", s.Key)
		}
		keys[s.Key] = true
		for _, c := range s.Pane {
			if (c < 'a' || c > 'z') && c != '-' {
				t.Errorf("%s: pane %q is not a word", s.Short, s.Pane)
				break
			}
		}
		if s.PaneKey() == "" {
			t.Errorf("%s: no pane key", s.Short)
		}
		if s.Resettable() != s.Documented {
			t.Errorf("%s: resettable and documented differ", s.Short)
		}
		switch s.Where {
		case WherePerson, WhereSystem, WhereEither:
		default:
			t.Errorf("%s: where is %q", s.Short, s.Where)
		}
	}
}

func TestServiceTableHasEveryNamedService(t *testing.T) {
	for _, short := range []string{
		"Camera", "Microphone", "ScreenCapture", "AudioCapture", "Accessibility", "ListenEvent", "PostEvent",
		"SystemPolicyAllFiles", "DeveloperTool", "SystemPolicyAppBundles", "SystemPolicyAppData",
		"SystemPolicyDesktopFolder", "SystemPolicyDocumentsFolder", "SystemPolicyDownloadsFolder",
		"SystemPolicyNetworkVolumes", "SystemPolicyRemovableVolumes", "SystemPolicySysAdminFiles", "AppleEvents",
		"AddressBook", "ContactsFull", "ContactsLimited", "Calendar", "Reminders", "Photos", "PhotosAdd",
		"BluetoothAlways", "SpeechRecognition", "MediaLibrary", "Motion",
	} {
		if _, ok := ServiceByShort(short); !ok {
			t.Errorf("%s is missing", short)
		}
	}
}

func TestServiceLookups(t *testing.T) {
	s, ok := ServiceByKey("kTCCServiceCamera")
	if !ok || s.Short != "Camera" || s.Pane != "camera" || !s.Resettable() {
		t.Errorf("camera: %+v %v", s, ok)
	}
	if _, ok := ServiceByKey("kTCCServicecamera"); ok {
		t.Error("the key match must be exact")
	}
	if _, ok := ServiceByKey("Camera"); ok {
		t.Error("a short name is not a key")
	}
	if _, ok := ServiceByShort("kTCCServiceCamera"); ok {
		t.Error("a key is not a short name")
	}
	if plain, described := PlainKey("kTCCServiceMadeUp"); described || !strings.Contains(plain, "not described") || !strings.Contains(plain, "kTCCServiceMadeUp") {
		t.Errorf("unknown key: %q %v", plain, described)
	}
	if plain, described := PlainKey("kTCCServiceMicrophone"); !described || plain != "Microphone" {
		t.Errorf("known key: %q %v", plain, described)
	}
}

func TestPaneKeyFallsBackToPrivacy(t *testing.T) {
	if k := (Service{}).PaneKey(); k != PanePrivacy {
		t.Errorf("%q", k)
	}
	if s, _ := ServiceByShort("ListenEvent"); s.PaneKey() != PanePrivacy {
		t.Errorf("input monitoring: %q", s.PaneKey())
	}
	if s, _ := ServiceByShort("ScreenCapture"); s.PaneKey() != "screen-recording" {
		t.Errorf("screen: %q", s.PaneKey())
	}
}

func TestServicesReturnsACopy(t *testing.T) {
	a := Services()
	a[0].Short = "Changed"
	if b := Services(); b[0].Short == "Changed" {
		t.Error("the table can be changed from outside")
	}
}

func TestDocumentedListIsPinned(t *testing.T) {
	var got []string
	for _, s := range Services() {
		if s.Documented {
			got = append(got, s.Short)
		}
	}
	sort.Strings(got)
	want := []string{
		"Accessibility", "AddressBook", "AppleEvents", "AudioCapture", "BluetoothAlways", "Calendar", "Camera",
		"DeveloperTool", "EnergyKitGuidance", "ExternalCameraMedia", "FileProviderDomain", "FileProviderPresence",
		"FocusStatus", "GameCenterFriends", "ListenEvent", "MediaLibrary", "Microphone", "Motion", "Photos",
		"PhotosAdd", "PostEvent", "Reminders", "RemoteDesktop", "ScreenCapture", "Siri", "SpeechRecognition",
		"SystemPolicyAllFiles", "SystemPolicyAppBundles", "SystemPolicyAppData", "SystemPolicyDesktopFolder",
		"SystemPolicyDocumentsFolder", "SystemPolicyDownloadsFolder", "SystemPolicyNetworkVolumes",
		"SystemPolicyRemovableVolumes", "SystemPolicySysAdminFiles", "UserTracking", "VirtualMachineNetworking",
		"WebBrowserPublicKeyCredential",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("documented list:\n got %v\nwant %v", got, want)
	}
}

func TestOnlyTheListedServicesAreResettable(t *testing.T) {
	// Listed, never reset: not on Apple's page under the name the database keeps.
	for _, short := range []string{"ContactsFull", "ContactsLimited", "Willow", "PersonalVoice"} {
		s, ok := ServiceByShort(short)
		if !ok {
			t.Fatalf("%s is missing", short)
		}
		if s.Resettable() {
			t.Errorf("%s must not be resettable", short)
		}
	}
	for _, short := range []string{"Camera", "AudioCapture", "SystemPolicyAppBundles", "Siri", "UserTracking", "WebBrowserPublicKeyCredential"} {
		if s, _ := ServiceByShort(short); !s.Resettable() {
			t.Errorf("%s must be resettable", short)
		}
	}
	if (Service{}).Resettable() {
		t.Error("an empty service must not be resettable")
	}
}

func TestReasonTextCoversEveryReason(t *testing.T) {
	for _, r := range []string{ReasonNoAccess, ReasonNotFound, ReasonLink, ReasonNotRegular, ReasonWrongOwner,
		ReasonWritableByOther, ReasonNotDatabase, ReasonUntestedVersion, ReasonWrongColumns, ReasonTooManyRows,
		ReasonTooSlow, ReasonChanged, ReasonOpenFailed, ReasonReadFailed, ReasonNoHome, ReasonCancelled,
		ReasonMacOSRefuses, ReasonOtherDevice, ReasonMoved, ReasonRootEngine} {
		if reasonText[r] == "" {
			t.Errorf("%s has no text", r)
		}
	}
	if !strings.Contains(ReasonText(ReasonNoAccess), "Full Disk Access") {
		t.Error("the no-access text must name Full Disk Access")
	}
	if ReasonText(ReasonUntestedVersion) != "macOS changed its privacy database; Preen cannot read it yet" {
		t.Error("the untested-version text changed")
	}
	if strings.Contains(ReasonText(ReasonMacOSRefuses), "Full Disk Access") {
		t.Error("only the no-access text may name Full Disk Access")
	}
	if ReasonMacOSRefuses != "macos-refuses" {
		t.Error("the reason is named macos-refuses")
	}
	if ReasonText("made-up") == "" {
		t.Error("an unknown reason needs a text")
	}
}
