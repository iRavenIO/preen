#!/bin/bash
# Fails when the app's sources could remove, move, rename or write a file, or
# start a program. All removal belongs to the engine. Spaces around
# punctuation are taken out before matching, so `write (to:` is caught like
# `write(to:`, names are matched where they start a word, and each file is
# also checked with its lines joined, so a call split over lines is caught.
# A comment that happens to contain a banned word fails too: that errs on the
# safe side, reword the comment.
set -eu
src=${1:-app/Sources}
fail=0
say() { echo "check-sources: $1" >&2; fail=1; }

[ -d "$src" ] || { echo "check-sources: no folder $src" >&2; exit 1; }

# Only Swift is allowed: C, Objective-C or assembly would escape this check.
other=$(find "$src" -type f ! -name '*.swift' ! -name '.DS_Store' | sort)
[ -z "$other" ] || say "files that are not Swift: $other"

# Calls that change files, run programs, or reach code by name. The C module
# may not be named outright (`Darwin.remove`).
banned='(^|[^[:alnum:]_])(removeItem|trashItem|moveItem|replaceItem|copyItem|linkItem|createFile|createDirectory|createSymbolicLink|setAttributes|changeFileAttributes|setResourceValue|setUbiquitous|evictUbiquitous|write\(to:|write\(toFile:|FileHandle\(forWriting|FileHandle\(forUpdating|fopen|freopen|fdopen|creat\(|truncate\(|ftruncate|mkdir|O_WRONLY|O_RDWR|O_CREAT|O_TRUNC|unlink|rmdir|rename|exchangedata|removefile|copyfile|clonefile|symlink|chmod|chown|chflags|setxattr|removexattr|utimes|futimes|openat|NSFileCoordinator|NSFileVersion|duplicate\(|openApplication|recycle|NSTask|NSUserUnixTask|NSUserAppleScriptTask|NSUserScriptTask|posix_spawn|popen|execl|execv|execve|fork\(|vfork|NSAppleScript|OSAScript|NSAppleEventDescriptor|AESend|LSOpen|dlopen|dlsym|NSClassFromString|NSSelectorFromString|classNamed|Selector\(|XPCSession|XPCListener|XPCPeerRequirement|XPCReceivedMessage|XPCDictionary|@_exported|SMJobBless|SMJobSubmit|SMJobRemove|SMLoginItemSetEnabled|SMCopyAllJobDictionaries|sel_registerName|sel_getUid|objc_|NSXPCConnection|NSXPCListener|XPC_CONNECTION_MACH_SERVICE_LISTENER|xpc_connection_create\(|xpc_connection_create_from_endpoint|SMAppService\.agent|SMAppService\.loginItem|AuthorizationCreate|AuthorizationExecuteWithPrivileges|kSMRight|\.load\(\)|@_silgen_name|@_cdecl|/bin/|/usr/bin/|/usr/sbin/|Darwin\.|Glibc\.)|(^|[^.[:alnum:]_])system\('

# C calls that share a name with common Swift methods. Written without a dot
# they are the C call, unless the file declares its own method of that name,
# which Swift then calls instead.
cnames='remove link open'


# Closes up spaces next to punctuation, keeping the spaces between words.
tight() { sed -E 's/[[:space:]]*([][(){}:.,=<>?!&|])[[:space:]]*/\1/g'; }

# The one name the engine reports when the system did not move an app, as the
# exact string "recycle-failed", is data the window has words for. It is taken
# out before matching, and nothing else of the word is: a call named recycle, or
# any longer string that starts with the word, is still refused.
reason() { sed 's/"recycle-failed"//g'; }

count=0
while IFS= read -r -d '' f; do
	count=$((count + 1))
	lines=$(tight < "$f" | reason) || { say "could not read $f"; continue; }
	joined=$(tr '\n' ' ' < "$f" | tight | reason) || { say "could not read $f"; continue; }

	hits=$(printf '%s\n' "$lines" | grep -nE "$banned" || true)
	if [ -n "$hits" ]; then
		say "calls that belong to the engine only in $f:
$hits"
	elif printf '%s' "$joined" | grep -qE "$banned"; then
		say "a call that belongs to the engine only, split over lines, in $f"
	fi
	for name in $cnames; do
		printf '%s\n' "$lines" | grep -qE "func $name\(" && continue
		c=$(printf '%s\n' "$lines" | grep -nE "(^|[^.[:alnum:]_])$name\(" || true)
		[ -z "$c" ] || say "a C call $name() in $f:
$c"
	done

	# The engine is the one program the app starts, from the engine client.
	procs=$(printf '%s\n' "$lines" | grep -nE '(^|[^[:alnum:]_])Process([^[:alnum:]_]|$)' || true)
	case "$f" in
	*/PreenKit/EngineClient.swift)
		n=$(printf '%s\n' "$procs" | grep -c 'Process()' || true)
		rest=$(printf '%s\n' "$procs" | grep -v 'Process()' | grep -v 'Process\.TerminationReason' | grep -v ':Process?$' | grep -v '^$' || true)
		[ "$n" -eq 1 ] || say "expected exactly one Process() in $f, found $n"
		[ -z "$rest" ] || say "other uses of Process in $f:
$rest" ;;
	*) [ -z "$procs" ] || say "Process used outside the engine client in $f:
$procs" ;;
	esac

	# NSWorkspace only for the three known calls: revealing the operations
	# log, opening the Full Disk Access page of System Settings, and reading
	# the icon of an app bundle (AppIcon.swift, once, which only reads).
	ws=$(printf '%s\n' "$lines" | grep -n 'NSWorkspace' || true)
	case "$f" in
	*/PreenUI/AppIcon.swift)
		bad=$(printf '%s\n' "$ws" | grep -vE '^[0-9]+:[[:space:]]*let image=NSWorkspace\.shared\.icon\(forFile:path\)$' | grep -v '^$' || true)
		wsn=$(printf '%s' "$joined" | grep -o 'NSWorkspace' | wc -l | tr -d ' ')
		[ "$wsn" -le 1 ] || say "NSWorkspace appears $wsn times in $f, expected once" ;;
	*/PreenUI/DoneView.swift)
		bad=$(printf '%s\n' "$ws" | grep -vE '^[0-9]+:[[:space:]]*NSWorkspace\.shared\.activateFileViewerSelecting\(\[PreenKit\.operationsLogURL\(' | grep -v '^$' || true) ;;
	*/PreenUI/FirstLaunchView.swift)
		bad=$(printf '%s\n' "$ws" | grep -vE '^[0-9]+:[[:space:]]*if let url=URL\(string:settingsURL\)\{NSWorkspace\.shared\.open\(url\)\}$' | grep -v '^$' || true) ;;
	*/PreenUI/FinderReveal.swift)
		# The one call that shows a bundle in the Finder: on a URL made from the path alone, once.
		bad=$(printf '%s\n' "$ws" | grep -vE '^[0-9]+:[[:space:]]*NSWorkspace\.shared\.activateFileViewerSelecting\(\[url\]\)$' | grep -v '^$' || true)
		wsn=$(printf '%s' "$joined" | grep -o 'NSWorkspace' | wc -l | tr -d ' ')
		[ "$wsn" -le 1 ] || say "NSWorkspace appears $wsn times in $f, expected once"
		urlb=$(printf '%s\n' "$lines" | grep -nE '(^|[^[:alnum:]_])(NS)?URL(Components)?([^[:alnum:]_]|$)' | grep -vE '^[0-9]+:[[:space:]]*let url=URL\(fileURLWithPath:path\)$' | grep -v '^$' || true)
		[ -z "$urlb" ] || say "a URL made from something other than the path alone in $f:
$urlb" ;;
	*/PreenUI/PrivacySettings.swift)
		# The table of pane keys: one open call, on a value made from the table.
		bad=$(printf '%s\n' "$ws" | grep -vE '^[0-9]+:[[:space:]]*NSWorkspace\.shared\.open\(url\)$' | grep -v '^$' || true)
		wsn=$(printf '%s' "$joined" | grep -o 'NSWorkspace' | wc -l | tr -d ' ')
		[ "$wsn" -le 1 ] || say "NSWorkspace appears $wsn times in $f, expected once"
		# Every address in the file is a System Settings address, and none is built by interpolation.
		lits=$(grep -oiE '"[a-z][a-z0-9+.-]*:[^"]*"' "$f" | grep -viE '^"x-apple\.systempreferences:' || true)
		[ -z "$lits" ] || say "an address that is not a System Settings page in $f:
$lits"
		built=$(grep -nE 'x-apple\.systempreferences:[^"]*\\\(' "$f" || true)
		[ -z "$built" ] || say "an address built from a value in $f:
$built"
		urls=$(printf '%s\n' "$lines" | grep -n 'URL(string:' | grep -vE '^[0-9]+:[[:space:]]*guard let url=URL\(string:address\(for:key\)\)else' | grep -v '^$' || true)
		[ -z "$urls" ] || say "a URL made from something other than the table in $f:
$urls"
		# No other way to make an address: any URL, NSURL or URLComponents
		# token outside that one line is refused, so is a string put together
		# with +, and so is a multi-line literal.
		anyurl=$(printf '%s\n' "$lines" | grep -nE '(^|[^[:alnum:]_])(NS)?URL(Components)?([^[:alnum:]_]|$)' | grep -vE '^[0-9]+:[[:space:]]*guard let url=URL\(string:address\(for:key\)\)else' | grep -v '^$' || true)
		[ -z "$anyurl" ] || say "a URL type used other than on the one line that reads the table in $f:
$anyurl"
		cat=$(grep -nE '\+' "$f" | grep -vE '^[0-9]+:[[:space:]]*//' || true)
		[ -z "$cat" ] || say "a + in code in $f, so a string may be joined from parts:
$cat"
		addr=$(grep -cE '^[[:space:]]*static func address\(for key: String\) -> String \{ table\[key\] \?\? fallback \}[[:space:]]*$' "$f" || true)
		[ "$addr" -eq 1 ] || say "address(for:) in $f is not exactly a read of the table"
		multi=$(grep -n '"""' "$f" || true)
		[ -z "$multi" ] || say "a multi-line string literal in $f:
$multi" ;;
	*) bad=$ws ;;
	esac
	[ -z "$bad" ] || say "NSWorkspace used for something other than the known calls in $f:
$bad"

	# Service management: only the one call that opens the Login Items page of
	# System Settings, alone on its line, once, in one named file. It never
	# registers or removes anything. The framework is imported nowhere else.
	sm=$(printf '%s\n' "$lines" | grep -n 'SMAppService' || true)
	case "$f" in
	*/PreenUI/LoginItemsSettings.swift)
		bad=$(printf '%s\n' "$sm" | grep -vE '^[0-9]+:[[:space:]]*SMAppService\.openSystemSettingsLoginItems\(\)[[:space:]]*$' | grep -v '^$' || true)
		n=$(printf '%s\n' "$sm" | grep -cE '^[0-9]+:[[:space:]]*SMAppService\.openSystemSettingsLoginItems\(\)[[:space:]]*$' || true)
		[ -z "$bad" ] || say "SMAppService used for something other than the one known call in $f:
$bad"
		[ "$n" -le 1 ] || say "the Login Items call appears $n times in $f, expected once"
		smcount=$(printf '%s' "$joined" | grep -o 'SMAppService' | wc -l | tr -d ' ')
		[ "$smcount" -le 1 ] || say "SMAppService appears $smcount times in $f, expected once"
		# The framework is named once, by the plain import and nothing else.
		sman=$(printf '%s\n' "$lines" | grep -n 'ServiceManagement' | grep -vE '^[0-9]+:import ServiceManagement$' || true)
		[ -z "$sman" ] || say "ServiceManagement named in a way other than the plain import in $f:
$sman"
		smn=$(printf '%s' "$joined" | grep -o 'ServiceManagement' | wc -l | tr -d ' ')
		[ "$smn" -le 1 ] || say "ServiceManagement appears $smn times in $f, expected once" ;;
	*/PreenKit/HelperService.swift)
		# The helper's registration: SMAppService.daemon with the one plist name,
		# followed by status, register or unregister(completionHandler:), and
		# nothing else of SMAppService. Every mention must be one of those calls.
		small=$(printf '%s' "$joined" | grep -o 'SMAppService' | wc -l | tr -d ' ')
		smgood=$(printf '%s' "$joined" | grep -oE 'SMAppService\.daemon\(plistName:Self\.plistName\)\.(status([^[:alnum:]_]|$)|register\(\)|unregister\(completionHandler:)' | wc -l | tr -d ' ')
		[ "$small" -eq "$smgood" ] || say "SMAppService used for something other than the daemon calls in $f:
$sm"
		[ "$smgood" -ge 1 ] || say "no daemon call in $f"
		plists=$(grep -oE '"[^"]*\.plist"' "$f" || true)
		[ "$plists" = '"dev.koushamad.preen.helper.plist"' ] || say "the plist name in $f is not the one constant:
$plists"
		pdecl=$(printf '%s\n' "$lines" | grep -E '(let|var) plistName([^[:alnum:]_]|$)' | sed -E 's/^[[:space:]]+//' || true)
		[ "$pdecl" = 'static let plistName="dev.koushamad.preen.helper.plist"' ] || say "plistName in $f is not declared once with the one constant:
$pdecl"
		sman=$(printf '%s\n' "$lines" | grep -n 'ServiceManagement' | grep -vE '^[0-9]+:import ServiceManagement$' || true)
		[ -z "$sman" ] || say "ServiceManagement named in a way other than the plain import in $f:
$sman"
		smn=$(printf '%s' "$joined" | grep -o 'ServiceManagement' | wc -l | tr -d ' ')
		[ "$smn" -eq 1 ] || say "ServiceManagement appears $smn times in $f, expected once" ;;
	*/PreenKit/LoginLaunch.swift)
		# The menu bar's launch at login: SMAppService.mainApp only.
		small=$(printf '%s' "$joined" | grep -o 'SMAppService' | wc -l | tr -d ' ')
		smgood=$(printf '%s' "$joined" | grep -oE 'SMAppService\.mainApp' | wc -l | tr -d ' ')
		[ "$small" -eq "$smgood" ] || say "SMAppService used for something other than mainApp in $f:
$sm"
		sman=$(printf '%s\n' "$lines" | grep -n 'ServiceManagement' | grep -vE '^[0-9]+:import ServiceManagement$' || true)
		[ -z "$sman" ] || say "ServiceManagement named in a way other than the plain import in $f:
$sman" ;;
	*)
		[ -z "$sm" ] || say "SMAppService used outside its named files in $f:
$sm"
		if printf '%s' "$joined" | grep -q 'ServiceManagement'; then
			say "ServiceManagement named outside its named files in $f"
		fi ;;
	esac

	# What the rules below are for: the root helper is reached through exactly
	# one door. One file (HelperClient.swift) opens one connection, to one
	# service name, with the signature check set before it is used. One file
	# (HelperService.swift) registers the helper, and only the helper model
	# asks it to. Everything that could reach another service, or reach these
	# calls by a back door, is refused: the Swift XPC types, imports with
	# attributes, names in backticks, a second copy of the service name, and
	# calls that look up classes or methods by name. A rule here may be too
	# strict on a comment; reword the comment.
	code=$(grep -v '^[[:space:]]*//' "$f" || true)
	jcode=$(printf '%s\n' "$code" | tr '\n' ' ')
	# An import that names XPC or ServiceManagement must be the plain line.
	# The file rules below say which files may have it.
	for fw in XPC ServiceManagement; do
		imps=$(printf '%s\n' "$code" | grep -nE "(^|[^[:alnum:]_])import([^[:alnum:]_]|$).*(^|[^[:alnum:]_])$fw([^[:alnum:]_]|$)" | grep -vE "^[0-9]+:import $fw[[:space:]]*$" || true)
		[ -z "$imps" ] || say "an import of $fw that is not the plain line in $f:
$imps"
		nall=$(printf '%s' "$jcode" | grep -oE "(^|[^[:alnum:]_])import[[:space:]]+$fw([^[:alnum:]_]|$)" | wc -l | tr -d ' ')
		nplain=$(printf '%s\n' "$code" | grep -cE "^import $fw[[:space:]]*$" || true)
		[ "$nall" -eq "$nplain" ] || say "an import of $fw split over lines in $f"
	done
	# A name in backticks can hide a second service name behind a plain word.
	ticks=$(printf '%s\n' "$code" | grep -n '`' || true)
	[ -z "$ticks" ] || say "a backtick outside a comment in $f:
$ticks"
	# The one service name and the one plist name are declared once each. No
	# other line may hold a string with the service name.
	named=$(printf '%s\n' "$lines" | grep -nE 'dev\.koushamad\.preen\.helper' | grep -vE '^[0-9]+:[[:space:]]*//' || true)
	case "$f" in
	*/PreenKit/HelperClient.swift)
		named=$(printf '%s\n' "$named" | grep -vE '^[0-9]+:[[:space:]]*(public )?static let (service|identifier)="dev\.koushamad\.preen\.helper"$|^[0-9]+:[[:space:]]*private let queue=DispatchQueue\(label:"dev\.koushamad\.preen\.helper-client"\)$' | grep -v '^$' || true)
		for decl in 'static let service' 'public static let identifier'; do
			nd=$(printf '%s\n' "$lines" | grep -cE "^[[:space:]]*$decl=\"dev\\.koushamad\\.preen\\.helper\"$" || true)
			[ "$nd" -le 1 ] || say "$decl is declared $nd times in $f, expected once"
		done
		nq=$(printf '%s\n' "$lines" | grep -cE 'DispatchQueue\(label:"dev\.koushamad\.preen\.helper-client"\)' || true)
		[ "$nq" -le 1 ] || say "the helper queue label appears $nq times in $f" ;;
	*/PreenKit/HelperService.swift)
		named=$(printf '%s\n' "$named" | grep -vE '^[0-9]+:[[:space:]]*static let plistName="dev\.koushamad\.preen\.helper\.plist"$' | grep -v '^$' || true) ;;
	esac
	[ -z "$named" ] || say "a string with the helper service name other than its one declaration in $f:
$named"
	# Class and method lookup by name is refused in the two helper files on top
	# of the global ban (classNamed, Selector(, NSClassFromString,
	# NSSelectorFromString).
	case "$f" in
	*/PreenKit/HelperClient.swift|*/PreenKit/HelperService.swift)
		dyn=$(printf '%s\n' "$lines" | grep -nE '(^|[^[:alnum:]_])(perform\(|performSelector|setValue\(|setValuesForKeys|value\(forKey|valueForKey)' || true)
		[ -z "$dyn" ] || say "a call by name in $f:
$dyn"
		jd=$(printf '%s' "$joined" | grep -oE '(^|[^[:alnum:]_])(perform\(|performSelector|setValue\(|setValuesForKeys|value\(forKey|valueForKey)' || true)
		[ -z "$jd" ] || say "a call by name, split over lines, in $f" ;;
	esac
	# Who may register or remove the helper, and who may make the service.
	# LoginLaunch.swift registers Preen's own login item; its row above allows
	# SMAppService.mainApp and nothing else of service management.
	case "$f" in
	*/PreenKit/HelperModel.swift|*/PreenKit/HelperService.swift|*/PreenKit/LoginLaunch.swift) ;;
	*)
		reg=$(printf '%s\n' "$lines" | grep -nE '\.(register\(\)|unregister\()' || true)
		[ -z "$reg" ] || say "register or unregister outside PreenKit/HelperModel.swift in $f:
$reg"
		if printf '%s' "$joined" | grep -qE '\.(register\(\)|unregister\()'; then
			say "register or unregister, split over lines, outside PreenKit/HelperModel.swift in $f"
		fi ;;
	esac
	case "$f" in
	*/PreenKit/HelperService.swift) ;;
	*/PreenKit/HelperModel.swift)
		# The one place that makes the service at start.
		mk=$(printf '%s\n' "$lines" | grep -nE 'SystemHelperService' | grep -vE '^[0-9]+:[[:space:]]*return HelperModel\(service:SystemHelperService\(\),' | grep -v '^$' || true)
		nmk=$(printf '%s' "$joined" | grep -o 'SystemHelperService' | wc -l | tr -d ' ')
		[ -z "$mk" ] && [ "$nmk" -le 1 ] || say "SystemHelperService named other than at the one place that makes it in $f:
$mk" ;;
	*)
		mk=$(printf '%s\n' "$lines" | grep -nE 'SystemHelperService' | grep -vE '^[0-9]+:[[:space:]]*//' || true)
		[ -z "$mk" ] || say "SystemHelperService named outside PreenKit/HelperService.swift and HelperModel.swift in $f:
$mk" ;;
	esac

	# XPC and the code-signing calls: only the helper client uses them, and only
	# the calls it needs. The connection is made once, to the one service name,
	# privileged, and its requirement is set before it is resumed.
	xtokens=$(printf '%s\n' "$lines" | grep -oE '(^|[^[:alnum:]_])(xpc_[A-Za-z0-9_]*|XPC_[A-Z0-9_]*|k?SecCode[A-Za-z0-9_]*|SecStaticCode[A-Za-z0-9_]*)' | sed -E 's/^[^[:alnum:]_]//' | sort -u || true)
	ximport=$(printf '%s\n' "$lines" | grep -nE '^import(XPC)$|^import XPC$' || true)
	case "$f" in
	*/PreenKit/HelperClient.swift)
		xallowed='^(xpc_connection_create_mach_service|xpc_connection_set_peer_code_signing_requirement|xpc_connection_set_event_handler|xpc_connection_resume|xpc_connection_cancel|xpc_connection_send_message_with_reply|xpc_dictionary_create|xpc_dictionary_set_data|xpc_dictionary_get_data|xpc_data_get_bytes|xpc_data_get_length|xpc_get_type|xpc_connection_t|xpc_object_t|XPC_TYPE_DICTIONARY|XPC_TYPE_ERROR|XPC_CONNECTION_MACH_SERVICE_PRIVILEGED|SecCode|SecStaticCode|SecCodeCopySelf|SecCodeCopyStaticCode|SecCodeCopySigningInformation|kSecCodeInfoTeamIdentifier)$'
		xbad=$(printf '%s\n' "$xtokens" | grep -vE "$xallowed" | grep -v '^$' || true)
		[ -z "$xbad" ] || say "XPC or code-signing names in $f that the helper client may not use:
$xbad"
		nmake=$(printf '%s' "$joined" | grep -o 'xpc_connection_create_mach_service(' | wc -l | tr -d ' ')
		gmake=$(printf '%s' "$joined" | grep -oE 'xpc_connection_create_mach_service\(Self\.service,[A-Za-z]+,UInt64\(XPC_CONNECTION_MACH_SERVICE_PRIVILEGED\)\)' | wc -l | tr -d ' ')
		[ "$nmake" -eq 1 ] && [ "$gmake" -eq 1 ] || say "the connection in $f is not made once, with the one service name and the privileged flag"
		sdecl=$(printf '%s\n' "$lines" | grep -E '(let|var) service([^[:alnum:]_]|$)' | sed -E 's/^[[:space:]]+//' || true)
		[ "$sdecl" = 'static let service="dev.koushamad.preen.helper"' ] || say "service in $f is not declared once with the one name:
$sdecl"
		nres=$(printf '%s' "$joined" | grep -o 'xpc_connection_resume(' | wc -l | tr -d ' ')
		pa=$(printf '%s' "$joined" | grep -bo 'xpc_connection_set_peer_code_signing_requirement(' | head -1 | cut -d: -f1)
		pb=$(printf '%s' "$joined" | grep -bo 'xpc_connection_resume(' | head -1 | cut -d: -f1)
		if [ -z "$pa" ] || [ -z "$pb" ] || [ "$nres" -ne 1 ] || [ "$pa" -ge "$pb" ]; then
			say "the requirement is not set before the one resume in $f"
		fi
		ximp=$(printf '%s\n' "$lines" | grep -c '^import XPC$' || true)
		[ "$ximp" -eq 1 ] || say "import XPC appears $ximp times in $f, expected once" ;;
	*)
		[ -z "$xtokens" ] || say "XPC or code-signing names outside PreenKit/HelperClient.swift in $f:
$xtokens"
		[ -z "$ximport" ] || say "import XPC outside PreenKit/HelperClient.swift in $f" ;;
	esac
done < <(find "$src" -type f -name '*.swift' -print0 | sort -z)

[ "$count" -gt 0 ] || say "no Swift files under $src"
[ -f "$src/PreenKit/EngineClient.swift" ] || say "no engine client at $src/PreenKit/EngineClient.swift"
if [ -f "$src/PreenUI/FirstLaunchView.swift" ]; then
	grep -qE 'settingsURL[[:space:]]*=[[:space:]]*"x-apple\.systempreferences:com\.apple\.preference\.security\?Privacy_AllFiles"' "$src/PreenUI/FirstLaunchView.swift" ||
		say "settingsURL in FirstLaunchView.swift is not the Full Disk Access page"
fi

if [ -f "$src/PreenUI/AppIcon.swift" ]; then
	n=$(grep -cE '^[[:space:]]*let image = NSWorkspace\.shared\.icon\(forFile: path\)[[:space:]]*$' "$src/PreenUI/AppIcon.swift" || true)
	[ "$n" -eq 1 ] || say "AppIcon.swift does not hold the icon call exactly once"
fi

if [ -f "$src/PreenUI/LoginItemsSettings.swift" ]; then
	n=$(grep -cE '^[[:space:]]*SMAppService\.openSystemSettingsLoginItems\(\)[[:space:]]*$' "$src/PreenUI/LoginItemsSettings.swift" || true)
	[ "$n" -eq 1 ] || say "LoginItemsSettings.swift does not hold the Login Items call exactly once"
fi

[ "$fail" -eq 0 ] || exit 1
echo "check-sources: ok"
