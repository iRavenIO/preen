#!/usr/bin/perl -T
# The per-file rules of check-sources.sh, which runs this and nothing else does.
# One process reads every file, because a process per rule and file took a
# minute. Reads NUL-ended paths on standard input and only reads files.
# Argument: the source folder, as given to check-sources.sh.
# Exit 0: nothing found. Exit 3: something found. Anything else: not run.
use strict;
use warnings;

my $src = defined $ARGV[0] ? $ARGV[0] : die "check-sources.pl: no source folder\n";
my $failed = 0;
my %said;
sub say_fail {
	my ($m) = @_;
	print STDERR "check-sources: $m\n" unless $said{$m}++;
	$failed = 1;
}

# Text is matched as bytes, with ASCII classes spelled out, so the caller's
# locale cannot change a decision.
my $S  = '[\t\n\x0B\x0C\r ]';    # a space
my $A  = 'A-Za-z0-9';            # letters and digits
my $W  = 'A-Za-z0-9_';           # a word character
# Where a rule lets something pass, a byte outside ASCII counts as part of a
# word: the exception then does not apply next to it.
my $WX = 'A-Za-z0-9_\x80-\xff';

# Spaces outside ASCII that a UTF-8 locale counts as spaces. A file that holds
# one is checked a second time with each read as a plain space, and either
# reading can refuse it.
my $WIDE = qr/\xc2[\x85\xa0]|\xe1\x9a\x80|\xe2\x80[\x80-\x8a\xa8\xa9\xaf]|\xe2\x81\x9f|\xe3\x80\x80|[\x1c-\x1f]/;

# Calls that change files, run programs, or reach code by name. The C module
# may not be named outright (`Darwin.remove`).
my $names = join '|',
	qw(removeItem trashItem moveItem replaceItem copyItem linkItem createFile createDirectory createSymbolicLink
	setAttributes changeFileAttributes setResourceValue setUbiquitous evictUbiquitous),
	'write\(to:', 'write\(toFile:', 'FileHandle\(forWriting', 'FileHandle\(forUpdating',
	qw(fopen freopen fdopen), 'creat\(', 'truncate\(',
	qw(ftruncate mkdir O_WRONLY O_RDWR O_CREAT O_TRUNC unlink rmdir rename exchangedata removefile copyfile
	clonefile symlink chmod chown chflags setxattr removexattr utimes futimes openat NSFileCoordinator
	NSFileVersion),
	'duplicate\(',
	qw(openApplication recycle NSTask NSUserUnixTask NSUserAppleScriptTask NSUserScriptTask posix_spawn popen
	execl execv execve), 'fork\(',
	qw(vfork NSAppleScript NSRunningApplication forceTerminate OSAScript NSAppleEventDescriptor AESend LSOpen
	dlopen dlsym NSClassFromString NSSelectorFromString classNamed), 'Selector\(',
	qw(XPCSession XPCListener XPCPeerRequirement XPCReceivedMessage XPCDictionary @_exported SMJobBless
	SMJobSubmit SMJobRemove SMLoginItemSetEnabled SMCopyAllJobDictionaries sel_registerName sel_getUid objc_
	NSXPCConnection NSXPCListener XPC_CONNECTION_MACH_SERVICE_LISTENER), 'xpc_connection_create\(',
	'xpc_connection_create_from_endpoint', 'SMAppService\.agent', 'SMAppService\.loginItem',
	qw(AuthorizationCreate AuthorizationExecuteWithPrivileges kSMRight), '\.load\(\)', '@_silgen_name', '@_cdecl',
	'/bin/', '/usr/bin/', '/usr/sbin/', 'Darwin\.', 'Glibc\.',
	"Foundation\\.(?:remove|link|system)(?:[^$WX]|\\z)", 'OutputStream\(', 'NSOutputStream',
	qw(fchmod fchown lchown lchmod fchflags lchflags linkat mkfifo mknod mkstemp mkdtemp fclonefileat fcopyfile
	fsetxattr fremovexattr), 'syscall\(';
my $banned = qr/(?:\A|[^$W])(?:$names)|(?:\A|[^.$W])system\(|\.terminate\(|(?:\A|[^$W])(?:let|var)\s+[$WX]+\s*(?::[^=]*)?=\s*(?:remove|link|system)(?:[^$WX(.?,]|\z)/;

# C calls that share a name with common Swift methods. Written without a dot
# they are the C call, unless the file declares its own method of that name,
# which Swift then calls instead.
my @cnames = qw(remove link open);

# Closes up spaces next to punctuation, keeping the spaces between words.
sub tight { $_[0] =~ s/$S*([\]\[(){}:.,=<>?!&|])$S*/$1/g }

# The one name the engine reports when the system did not move an app, as the
# exact string "recycle-failed", is data the window has words for. It is taken
# out before matching, and nothing else of the word is: a call named recycle, or
# any longer string that starts with the word, is still refused.
sub reason { $_[0] =~ s/"recycle-failed"//g }

# Ending a program is banned (`.terminate(` on any other app or process). Only Preen's own quit, `NSApp.terminate(`
# and `NSApplication.shared.terminate(`, and the engine client's own `p.terminate()` on the engine process stay.
sub own { $_[0] =~ s/NSApp\.terminate\(//g; $_[0] =~ s/NSApplication\.shared\.terminate\(//g }
# `p.terminate()` is allowed in the engine client only.
sub engine { $_[0] =~ s/(?:\A|[^$WX.])p\.terminate\(\)//g }
# The Endpoint Security monitor reads fields of Apple's event structure whose names hold banned words. These
# are reads; nothing is removed, renamed or exchanged. Only the exact expressions are taken out, in ESClientA.swift
# and ESFollow.swift only,
# and only between the listed characters: a longer name or a call keeps the word and is refused.
sub events { $_[0] =~ s/(\A|[\t\n\x0B\x0C\r (\[,:=\{])message\.pointee\.event\.(?:unlink\.target|rename|exchangedata\.file[12])(\z|[\]\t\n\x0B\x0C\r ,.:\}\);])/$1eventField$2/g }

# The monitor's word for a moved file is data the helper reads. Only the exact string goes, in one file.
sub wire { $_[0] =~ s/"rename"//g }
# The listener for the end of an app reads where that app was. Only this exact read goes, in AppEndWatcher.swift.
sub ends { $_[0] =~ s/\(note\.userInfo\?\[key\]$S*as\?$S*NSRunningApplication\)\?\.bundleURL\?\.path//g }

# Lines as grep sees them: a last line needs no newline, an empty file has none.
sub lines_of {
	my @l = split /\n/, $_[0], -1;
	pop @l if @l && $l[-1] eq '';
	return @l;
}
# Lines as a shell variable hands them on: no empty lines at the end, and
# at least one line.
sub held {
	my @l = @_;
	pop @l while @l && $l[-1] eq '';
	return @l ? @l : ('');
}
# The matching lines, each with its number.
sub numbered {
	my ($re, $l) = @_;
	return map { $l->[$_] =~ $re ? ($_ + 1) . ":$l->[$_]" : () } 0 .. $#$l;
}
sub count_in {
	my ($re, $text) = @_;
	my $n = 0;
	$n++ while $text =~ /$re/g;
	return $n;
}
# Numbered lines that are not the one allowed form.
sub not_allowed {
	my ($re, @l) = @_;
	return grep { $_ !~ $re && $_ ne '' } @l;
}
sub block { return join "\n", @_ }

sub check {
	my ($f, $text) = @_;
	my $ex = $f =~ m{/Sources/PreenKit/EngineClient\.swift\z} ? \&engine : undef;
	$ex = \&events if $f eq "$src/PreenMonitor/ESClientA.swift" || $f eq "$src/PreenMonitor/ESFollow.swift";
	$ex = \&ends if $f eq "$src/Preen/AppEndWatcher.swift";
	$ex = \&wire if $f eq "$src/PreenMonitorCore/FollowMessages.swift";
	my $clean = sub {
		my ($s) = @_;
		tight($s);
		reason($s);
		own($s);
		$ex->($s) if $ex;
		$s =~ tr/\0//d;
		return $s;
	};

	my @raw = lines_of($text);
	my @lines = held(map { $clean->($_) } @raw);
	(my $joined = $text) =~ tr/\n/ /;
	$joined = $clean->($joined);

	my @hits = numbered($banned, \@lines);
	if (@hits) {
		say_fail("calls that belong to the engine only in $f:\n" . block(@hits));
	} elsif ($joined =~ $banned) {
		say_fail("a call that belongs to the engine only, split over lines, in $f");
	}
	for my $name (@cnames) {
		next if grep { /func $name\(/ } @lines;
		my @c = numbered(qr/(?:\A|[^.$W])$name\(/, \@lines);
		say_fail("a C call $name() in $f:\n" . block(@c)) if @c;
	}

	# The arguments of a program are read in one file of the monitor, and its environment nowhere.
	my $arguments = qr/es_exec_arg(?:_count)?(?:[^$W]|\z)/;
	if ($f ne "$src/PreenMonitor/ESArguments.swift" && $joined =~ $arguments) {
		say_fail("the arguments of a program are read outside ESArguments.swift in $f");
	}
	say_fail("the environment of a program is read in $f") if $joined =~ /es_exec_env/;

	# The engine is the one program the app starts, from the engine client.
	my $process = qr/(?:\A|[^$W])Process(?:[^$W]|\z)/;
	my @procs = numbered($process, \@lines);
	if ($f =~ m{/PreenKit/EngineClient\.swift\z}) {
		my $n = grep { /Process\(\)/ } @procs;
		my @rest = grep { !/Process\(\)/ && !/Process\.TerminationReason/ && !/:Process\?\z/ && $_ ne '' } @procs;
		say_fail("expected exactly one Process() in $f, found $n") unless $n == 1;
		say_fail("other uses of Process in $f:\n" . block(@rest)) if @rest;
	} elsif (@procs) {
		say_fail("Process used outside the engine client in $f:\n" . block(@procs));
	}

	# NSWorkspace only for the three known calls: revealing the operations
	# log, opening the Full Disk Access page of System Settings, and reading
	# the icon of an app bundle (AppIcon.swift, once, which only reads). The
	# sleep and wake observers of SystemStateWatcher.swift and the one of AppEndWatcher.swift are allowed too: they only listen.
	my @ws = numbered(qr/NSWorkspace/, \@lines);
	my @bad;
	my $at_most = sub {
		my ($max, $expected) = @_;
		my $n = count_in(qr/NSWorkspace/, $joined);
		say_fail("NSWorkspace appears $n times in $f, expected $expected") if $n > $max;
	};
	my $start = qr/\A[0-9]+:$S*/;
	my $url_type = qr/(?:\A|[^$W])(?:NS)?URL(?:Components)?(?:[^$W]|\z)/;
	if ($f =~ m{/PreenUI/AppIcon\.swift\z}) {
		@bad = not_allowed(qr/${start}let image=NSWorkspace\.shared\.icon\(forFile:path\)\z/, @ws);
		$at_most->(1, 'once');
	} elsif ($f =~ m{/PreenUI/DoneView\.swift\z}) {
		@bad = not_allowed(qr/${start}NSWorkspace\.shared\.activateFileViewerSelecting\(\[PreenKit\.operationsLogURL\(/, @ws);
	} elsif ($f =~ m{/PreenUI/FirstLaunchView\.swift\z}) {
		@bad = not_allowed(qr/${start}if let url=URL\(string:settingsURL\)\{NSWorkspace\.shared\.open\(url\)\}\z/, @ws);
	} elsif ($f =~ m{/PreenUI/AppStorePage\.swift\z}) {
		# The one page of the App Store: one open call, on one address that is written out.
		@bad = not_allowed(qr/${start}if let url=URL\(string:page\)\{NSWorkspace\.shared\.open\(url\)\}\z/, @ws);
		$at_most->(1, 'once');
		my $page = grep { /\A$S*static let page = "macappstore:\/\/showUpdatesPage"$S*\z/ } @raw;
		say_fail("the page of the App Store in $f is not the known one") unless $page == 1;
		my @urlb = not_allowed(qr/${start}if let url=URL\(string:page\)/, numbered($url_type, \@lines));
		say_fail("another address in $f:\n" . block(@urlb)) if @urlb;
	} elsif ($f =~ m{/PreenUI/FinderReveal\.swift\z}) {
		# The one call that shows a bundle in the Finder: on a URL made from the path alone, once.
		@bad = not_allowed(qr/${start}NSWorkspace\.shared\.activateFileViewerSelecting\(\[url\]\)\z/, @ws);
		$at_most->(1, 'once');
		my @urlb = not_allowed(qr/${start}let url=URL\(fileURLWithPath:path\)\z/, numbered($url_type, \@lines));
		say_fail("a URL made from something other than the path alone in $f:\n" . block(@urlb)) if @urlb;
	} elsif ($f =~ m{/PreenUI/PrivacySettings\.swift\z}) {
		# The table of pane keys: one open call, on a value made from the table.
		@bad = not_allowed(qr/${start}NSWorkspace\.shared\.open\(url\)\z/, @ws);
		$at_most->(1, 'once');
		# Every address in the file is a System Settings address, and none is built by interpolation.
		my @lits = grep { !/\A"x-apple\.systempreferences:/i } map { /"[A-Za-z][A-Za-z0-9+.-]*:[^"]*"/g } @raw;
		say_fail("an address that is not a System Settings page in $f:\n" . block(@lits)) if @lits;
		my @built = numbered(qr/x-apple\.systempreferences:[^"]*\\\(/, \@raw);
		say_fail("an address built from a value in $f:\n" . block(@built)) if @built;
		my $read_table = qr/${start}guard let url=URL\(string:address\(for:key\)\)else/;
		my @urls = not_allowed($read_table, numbered(qr/URL\(string:/, \@lines));
		say_fail("a URL made from something other than the table in $f:\n" . block(@urls)) if @urls;
		# No other way to make an address: any URL, NSURL or URLComponents
		# token outside that one line is refused, so is a string put together
		# with +, and so is a multi-line literal.
		my @anyurl = not_allowed($read_table, numbered($url_type, \@lines));
		say_fail("a URL type used other than on the one line that reads the table in $f:\n" . block(@anyurl)) if @anyurl;
		my @plus = grep { !m{\A[0-9]+:$S*//} } numbered(qr/\+/, \@raw);
		say_fail("a + in code in $f, so a string may be joined from parts:\n" . block(@plus)) if @plus;
		my $addr = grep { /\A$S*static func address\(for key: String\) -> String \{ table\[key\] \?\? fallback \}$S*\z/ } @raw;
		say_fail("address(for:) in $f is not exactly a read of the table") unless $addr == 1;
		my @multi = numbered(qr/"""/, \@raw);
		say_fail("a multi-line string literal in $f:\n" . block(@multi)) if @multi;
	} elsif ($f eq "$src/Preen/SystemStateWatcher.swift") {
		# Observing only: the notification centre of the workspace and four observers of sleep and wake.
		@bad = not_allowed(qr/${start}(?:let ws=NSWorkspace\.shared\.notificationCenter|watch\(ws,NSWorkspace\.willSleepNotification\)\{\$0\.sleeping=true\}|watch\(ws,NSWorkspace\.didWakeNotification\)\{\$0\.sleeping=false\}|watch\(ws,NSWorkspace\.screensDidSleepNotification\)\{\$0\.screensOff=true\}|watch\(ws,NSWorkspace\.screensDidWakeNotification\)\{\$0\.screensOff=false\})\z/, @ws);
		$at_most->(5, 'at most 5');
		my @more = numbered(qr/\.open\(|activateFileViewerSelecting|launchApplication|openApplication|(?:\A|[^$W])Process(?:[^$W]|\z)/, \@lines);
		say_fail("SystemStateWatcher.swift does more than listen in $f:\n" . block(@more)) if @more;
	} elsif ($f eq "$src/Preen/AppEndWatcher.swift") {
		# Observing only: the end of an app.
		@bad = not_allowed(qr/${start}let (?:ws=NSWorkspace\.shared\.notificationCenter|key=NSWorkspace\.applicationUserInfoKey|name=NSWorkspace\.didTerminateApplicationNotification)\z/, @ws);
		$at_most->(3, 'at most 3');
		my @more = numbered(qr/\.open\(|terminate\(|forceTerminate|activate|launchApplication|openApplication|(?:\A|[^$W])Process(?:[^$W]|\z)/, \@lines);
		say_fail("AppEndWatcher.swift does more than listen in $f:\n" . block(@more)) if @more;
	} else {
		@bad = @ws;
	}
	# A shell variable holding only empty text counts as nothing found.
	say_fail("NSWorkspace used for something other than the known calls in $f:\n" . block(@bad)) if block(@bad) ne '';

	# Service management: only the one call that opens the Login Items page of
	# System Settings, alone on its line, once, in one named file. It never
	# registers or removes anything. The framework is imported nowhere else.
	my @sm = numbered(qr/SMAppService/, \@lines);
	my $plain_import = sub {
		my @sman = not_allowed(qr/\A[0-9]+:import ServiceManagement\z/, numbered(qr/ServiceManagement/, \@lines));
		say_fail("ServiceManagement named in a way other than the plain import in $f:\n" . block(@sman)) if @sman;
	};
	my $sm_all = sub { return count_in(qr/SMAppService/, $joined) };
	if ($f =~ m{/PreenUI/LoginItemsSettings\.swift\z}) {
		my $call = qr/${start}SMAppService\.openSystemSettingsLoginItems\(\)$S*\z/;
		my @other = not_allowed($call, @sm);
		my $n = grep { $_ =~ $call } @sm;
		say_fail("SMAppService used for something other than the one known call in $f:\n" . block(@other)) if @other;
		say_fail("the Login Items call appears $n times in $f, expected once") if $n > 1;
		my $smcount = $sm_all->();
		say_fail("SMAppService appears $smcount times in $f, expected once") if $smcount > 1;
		# The framework is named once, by the plain import and nothing else.
		$plain_import->();
		my $smn = count_in(qr/ServiceManagement/, $joined);
		say_fail("ServiceManagement appears $smn times in $f, expected once") if $smn > 1;
	} elsif ($f =~ m{/PreenKit/HelperService\.swift\z}) {
		# The helper's registration: SMAppService.daemon with the one plist name,
		# followed by status, register or unregister(completionHandler:), and
		# nothing else of SMAppService. Every mention must be one of those calls.
		my $good = count_in(qr/SMAppService\.daemon\(plistName:Self\.plistName\)\.(?:status(?:[^$WX]|\z)|register\(\)|unregister\(completionHandler:)/, $joined);
		say_fail("SMAppService used for something other than the daemon calls in $f:\n" . block(@sm)) unless $sm_all->() == $good;
		say_fail("no daemon call in $f") unless $good >= 1;
		my $plists = block(map { /"[^"]*\.plist"/g } @raw);
		say_fail("the plist name in $f is not the one constant:\n$plists")
			unless $plists eq '"dev.koushamad.preen.helper.plist"';
		my $pdecl = block(map { (my $l = $_) =~ s/\A$S+//; $l } grep { /(?:let|var) plistName(?:[^$W]|\z)/ } @lines);
		say_fail("plistName in $f is not declared once with the one constant:\n$pdecl")
			unless $pdecl eq 'static let plistName="dev.koushamad.preen.helper.plist"';
		$plain_import->();
		my $smn = count_in(qr/ServiceManagement/, $joined);
		say_fail("ServiceManagement appears $smn times in $f, expected once") unless $smn == 1;
	} elsif ($f =~ m{/PreenKit/LoginLaunch\.swift\z}) {
		# The menu bar's launch at login: SMAppService.mainApp only.
		say_fail("SMAppService used for something other than mainApp in $f:\n" . block(@sm))
			unless $sm_all->() == count_in(qr/SMAppService\.mainApp/, $joined);
		$plain_import->();
	} else {
		say_fail("SMAppService used outside its named files in $f:\n" . block(@sm)) if @sm;
		say_fail("ServiceManagement named outside its named files in $f") if $joined =~ /ServiceManagement/;
	}

	# The on-device model: one file may name its framework, and nothing may
	# name the model that runs off this Mac.
	unless ($f eq "$src/PreenKit/AppleOpinion.swift") {
		my @fm = numbered(qr/(?:\A|[^$W])(?:FoundationModels|SystemLanguageModel|LanguageModelSession)(?:[^$W]|\z)/, \@raw);
		say_fail("the on-device model used outside AppleOpinion.swift in $f:\n" . block(@fm)) if @fm;
	}
	my @cloud = numbered(qr/private_?cloud/i, \@raw);
	say_fail("Private Cloud Compute named in $f:\n" . block(@cloud)) if @cloud;

	# Pictures are read and measured in two files. Neither has a way to write, and
	# the one open call of the reader takes no link, waits on no pipe and only reads.
	my @pcode = grep { !m{\A[0-9]+:$S*//} } numbered(qr/(?:\A|[^$W])(?:ImageIO|Vision|CGImageSource\w*|VN[A-Z]\w*)(?:[^$W]|\z)/, \@raw);
	my @dest = numbered(qr/CGImageDestination/, \@raw);
	say_fail("a picture writer named in $f:\n" . block(@dest)) if @dest;
	if ($f eq "$src/PreenKit/PictureReader.swift" || $f eq "$src/PreenKit/PicturePrint.swift") {
		my @out = numbered(qr/FileManager|FileHandle|OutputStream|OutputFileStream|NSFileManager|(?:\A|[^$W])p?writev?(?:[^$W]|\z)|(?:\A|[^$W])f?setxattr(?:[^$W]|\z)/, \@raw);
		say_fail("a way to write named in $f:\n" . block(@out)) if @out;
		my @net = numbered(qr/URLSession/, \@raw);
		say_fail("a way to send named in $f:\n" . block(@net)) if @net;
	} else {
		say_fail("Vision or ImageIO used outside the two picture files in $f:\n" . block(@pcode)) if @pcode;
	}
	# A picture is opened by the reader only: no call of the window loads one from a path or an address.
	if ($f =~ m{/Sources/(?:PreenKit|PreenUI)/}) {
		my $load = qr/(?:\A|[^$W])(?:(?:NSImage|CIImage)(?:\.init)?\((?:contentsOf|byReferencing)|CGDataProvider(?:\.init)?\((?:url|filename):)|\((?:withContentsOf|contentsOfFile)/;
		my @loads = numbered($load, \@lines);
		if (@loads) {
			say_fail("a picture loaded from a path or address in $f:\n" . block(@loads));
		} elsif ($joined =~ $load) {
			say_fail("a picture loaded from a path or address, split over lines, in $f");
		}
	}
	my @fopen = numbered(qr/Foundation\.open(?:[^$W]|\z)/, \@lines);
	if ($f eq "$src/PreenKit/PictureReader.swift") {
		my $only = qr/\A[0-9]+:$S*let fd=Foundation\.open\(path,O_RDONLY\|O_NOFOLLOW\|O_NONBLOCK\|O_CLOEXEC\)\z/;
		my @opens = numbered(qr/(?:\A|[^$W])open(?:[^$W]|\z)/, [ map { m{\A$S*//} ? '' : $_ } @lines ]);
		say_fail("the reader opens a file in another way in $f:\n" . block(not_allowed($only, @opens)))
			if not_allowed($only, @opens) || @opens != 1;
	} elsif ($f eq "$src/PreenFilter/CodeReader.swift") {
		# The network filter reads one file, an app's Info.plist, the same way: no link, no wait, read only.
		my $only = qr/\A[0-9]+:$S*let fd=Foundation\.open\(plist,O_RDONLY\|O_NOFOLLOW\|O_NONBLOCK\|O_CLOEXEC\)\z/;
		my @opens = numbered(qr/(?:\A|[^$W])open(?:[^$W]|\z)/, [ map { m{\A$S*//} ? '' : $_ } @lines ]);
		say_fail("the code reader opens a file in another way in $f:\n" . block(not_allowed($only, @opens)))
			if not_allowed($only, @opens) || @opens != 1;
	} else {
		say_fail("Foundation.open used outside the picture reader in $f:\n" . block(@fopen)) if @fopen;
	}

	# What the rules below are for: the root helper is reached through exactly
	# one door. One file (HelperClient.swift) opens one connection, to one
	# service name, with the signature check set before it is used. One file
	# (HelperService.swift) registers the helper, and only the helper model
	# asks it to. Everything that could reach another service, or reach these
	# calls by a back door, is refused: the Swift XPC types, imports with
	# attributes, names in backticks, a second copy of the service name, and
	# calls that look up classes or methods by name. A rule here may be too
	# strict on a comment; reword the comment.
	my @code = held(grep { !m{\A$S*//} } @raw);
	my $jcode = block(@code) . "\n";
	$jcode =~ tr/\n/ /;
	$jcode =~ tr/\0//d;
	# An import that names XPC or ServiceManagement must be the plain line.
	# The file rules below say which files may have it.
	for my $fw (qw(XPC ServiceManagement SystemExtensions)) {
		my @imps = grep { !/\A[0-9]+:import $fw$S*\z/ }
			numbered(qr/(?:\A|[^$W])import(?:[^$W]|\z).*(?:\A|[^$W])$fw(?:[^$W]|\z)/, \@code);
		say_fail("an import of $fw that is not the plain line in $f:\n" . block(@imps)) if @imps;
		my $nall = count_in(qr/(?:\A|[^$W])import$S+$fw(?:[^$W]|\z)/, $jcode);
		my $nplain = grep { /\Aimport $fw$S*\z/ } @code;
		say_fail("an import of $fw split over lines in $f") unless $nall == $nplain;
	}
	# A name in backticks can hide a second service name behind a plain word.
	my @ticks = numbered(qr/`/, \@code);
	say_fail("a backtick outside a comment in $f:\n" . block(@ticks)) if @ticks;
	# The one service name and the one plist name are declared once each. No
	# other line may hold a string with the service name.
	my @named = grep { !m{\A[0-9]+:$S*//} } numbered(qr/dev\.koushamad\.preen\.helper/, \@lines);
	# The monitor's one file of XPC, by its exact path, and the network filter's.
	my $monitor = $f eq "$src/PreenMonitor/HelperConnection.swift";
	my $netlink = $f eq "$src/PreenFilter/HelperLink.swift";
	if ($f =~ m{/PreenKit/HelperClient\.swift\z}) {
		@named = not_allowed(qr/${start}(?:public )?static let (?:service|identifier)="dev\.koushamad\.preen\.helper"\z|\A[0-9]+:$S*private let queue=DispatchQueue\(label:"dev\.koushamad\.preen\.helper-client"\)\z/, @named);
		for my $decl ('static let service', 'public static let identifier') {
			my $nd = grep { /\A$S*$decl="dev\.koushamad\.preen\.helper"\z/ } @lines;
			say_fail("$decl is declared $nd times in $f, expected once") if $nd > 1;
		}
		my $nq = grep { /DispatchQueue\(label:"dev\.koushamad\.preen\.helper-client"\)/ } @lines;
		say_fail("the helper queue label appears $nq times in $f") if $nq > 1;
	} elsif ($monitor) {
		# Its own service name, and the helper's identifier for the requirement.
		@named = not_allowed(qr/${start}static let (?:service="dev\.koushamad\.preen\.helper\.monitor"|identifier="dev\.koushamad\.preen\.helper")\z/, @named);
	} elsif ($netlink) {
		@named = not_allowed(qr/${start}static let (?:service="dev\.koushamad\.preen\.helper\.network"|identifier="dev\.koushamad\.preen\.helper")\z/, @named);
	} elsif ($f =~ m{/PreenKit/HelperService\.swift\z}) {
		@named = not_allowed(qr/${start}static let plistName="dev\.koushamad\.preen\.helper\.plist"\z/, @named);
	}
	say_fail("a string with the helper service name other than its one declaration in $f:\n" . block(@named)) if @named;
	# Class and method lookup by name is refused in the two helper files on top
	# of the global ban (classNamed, Selector(, NSClassFromString,
	# NSSelectorFromString).
	if ($monitor || $netlink || $f =~ m{/PreenKit/Helper(?:Client|Service)\.swift\z}) {
		my $byname = qr/(?:\A|[^$W])(?:perform\(|performSelector|setValue\(|setValuesForKeys|value\(forKey|valueForKey)/;
		my @dyn = numbered($byname, \@lines);
		say_fail("a call by name in $f:\n" . block(@dyn)) if @dyn;
		say_fail("a call by name, split over lines, in $f") if $joined =~ $byname;
	}
	# Who may register or remove the helper, and who may make the service.
	# LoginLaunch.swift registers Preen's own login item; its row above allows
	# SMAppService.mainApp and nothing else of service management.
	if ($f !~ m{/PreenKit/(?:HelperModel|HelperService|LoginLaunch)\.swift\z}) {
		my $reg = qr/\.(?:register\(\)|unregister\()/;
		my @reg = numbered($reg, \@lines);
		say_fail("register or unregister outside PreenKit/HelperModel.swift in $f:\n" . block(@reg)) if @reg;
		say_fail("register or unregister, split over lines, outside PreenKit/HelperModel.swift in $f") if $joined =~ $reg;
	}
	if ($f !~ m{/PreenKit/HelperService\.swift\z}) {
		my @mk = numbered(qr/SystemHelperService/, \@lines);
		if ($f =~ m{/PreenKit/HelperModel\.swift\z}) {
			# The one place that makes the service at start.
			@mk = not_allowed(qr/${start}return HelperModel\(service:SystemHelperService\(\),/, @mk);
			my $nmk = count_in(qr/SystemHelperService/, $joined);
			say_fail("SystemHelperService named other than at the one place that makes it in $f:\n" . block(@mk))
				if @mk || $nmk > 1;
		} else {
			@mk = grep { !m{\A[0-9]+:$S*//} } @mk;
			say_fail("SystemHelperService named outside PreenKit/HelperService.swift and HelperModel.swift in $f:\n" . block(@mk)) if @mk;
		}
	}

	# The monitor's system extension: one file asks macOS about it. It makes at
	# most one request of each kind, each for the one identifier, and only the
	# monitor model makes the service.
	if ($f eq "$src/PreenKit/MonitorService.swift") {
		my $nimp = grep { $_ eq 'import SystemExtensions' } @lines;
		say_fail("import SystemExtensions appears $nimp times in $f, expected once") unless $nimp == 1;
		for my $kind (qw(activationRequest deactivationRequest propertiesRequest)) {
			my $all = count_in(qr/(?:\A|[^$W])$kind/, $joined);
			my $good = count_in(qr/OSSystemExtensionRequest\.$kind\(forExtensionWithIdentifier:Self\.identifier,/, $joined);
			say_fail("$kind in $f is not made once at most, for the one identifier") unless $all == $good && $all <= 1;
		}
		my $mdecl = block(map { (my $l = $_) =~ s/\A$S+//; $l } grep { /(?:let|var) identifier(?:[^$W]|\z)/ } @lines);
		say_fail("identifier in $f is not declared once with the monitor's:\n$mdecl")
			unless $mdecl eq 'static let identifier="dev.koushamad.preen.monitor"';
	} elsif ($f eq "$src/PreenKit/FilterService.swift") {
		filter_service($f, \@lines, $joined);
	} else {
		my $ext = qr/OSSystemExtension|(?:\A|[^$W])SystemExtensions(?:[^$W]|\z)/;
		my @ext = numbered($ext, \@lines);
		say_fail("the system extension framework used outside PreenKit/MonitorService.swift in $f:\n" . block(@ext)) if @ext;
		say_fail("the system extension framework, split over lines, outside PreenKit/MonitorService.swift in $f") if $joined =~ $ext;
		my @mm = numbered(qr/SystemMonitorService/, \@lines);
		if ($f eq "$src/PreenKit/MonitorModel.swift") {
			@mm = not_allowed(qr/${start}return MonitorModel\(service:SystemMonitorService\(\),/, @mm);
			say_fail("SystemMonitorService named other than at the one place that makes it in $f:\n" . block(@mm))
				if @mm || count_in(qr/SystemMonitorService/, $joined) > 1;
		} else {
			@mm = grep { !m{\A[0-9]+:$S*//} } @mm;
			say_fail("SystemMonitorService named outside PreenKit/MonitorService.swift and MonitorModel.swift in $f:\n" . block(@mm)) if @mm;
		}
	}

	# The network filter's configuration: one file asks macOS, and only the
	# filter model makes the service. The extension has its own rules below.
	if ($f ne "$src/PreenKit/FilterService.swift" && index($f, "$src/PreenFilter/") != 0) {
		my @nf = grep { !m{\A[0-9]+:$S*//} } numbered(qr/(?:\A|[^$W])NEFilter[$W]*/, \@lines);
		say_fail("the filter configuration used outside PreenKit/FilterService.swift in $f:\n" . block(@nf)) if @nf;
		my @fs = numbered(qr/SystemFilterService/, \@lines);
		if ($f eq "$src/PreenKit/FilterModel.swift") {
			@fs = not_allowed(qr/${start}return FilterModel\(service:SystemFilterService\(\),/, @fs);
			say_fail("SystemFilterService named other than at the one place that makes it in $f:\n" . block(@fs))
				if @fs || count_in(qr/SystemFilterService/, $joined) > 1;
		} else {
			@fs = grep { !m{\A[0-9]+:$S*//} } @fs;
			say_fail("SystemFilterService named outside PreenKit/FilterService.swift and FilterModel.swift in $f:\n" . block(@fs)) if @fs;
		}
	}

	# XPC and the code-signing calls: only the helper client of the app and the
	# helper connection of the monitor use them, and only the calls they need.
	# Each makes its connection once, to its one service name, privileged, and
	# sets the requirement before the connection is resumed.
	my %seen;
	for my $l (@lines) {
		$seen{$1} = 1 while $l =~ /(?:\A|[^$W])(xpc_[$W]*|XPC_[A-Z0-9_]*|k?SecCode[$W]*|SecStaticCode[$W]*)/g;
	}
	my @xtokens = sort keys %seen;
	my @ximport = grep { /\A[0-9]+:import(?:XPC)\z|\A[0-9]+:import XPC\z/ } numbered(qr/import/, \@lines);
	my $client = $f =~ m{/PreenKit/HelperClient\.swift\z};
	if ($client || $monitor || $netlink) {
		my %allowed = map { $_ => 1 } qw(xpc_connection_create_mach_service xpc_connection_set_peer_code_signing_requirement
			xpc_connection_set_event_handler xpc_connection_resume xpc_connection_cancel xpc_connection_send_message_with_reply
			xpc_dictionary_create xpc_dictionary_set_data xpc_dictionary_get_data xpc_dictionary_get_uint64
			xpc_get_type xpc_connection_t xpc_object_t XPC_TYPE_DICTIONARY XPC_TYPE_ERROR XPC_CONNECTION_MACH_SERVICE_PRIVILEGED
			SecCode SecStaticCode SecCodeCopySelf SecCodeCopyStaticCode SecCodeCopySigningInformation kSecCodeInfoTeamIdentifier);
		@allowed{qw(xpc_data_get_bytes xpc_data_get_length)} = (1, 1) if $client;
		# The filter sends without asking for a reply.
		if ($netlink) {
			delete $allowed{xpc_connection_send_message_with_reply};
			$allowed{xpc_connection_send_message} = 1;
		}
		my $who = $client ? 'helper client' : $monitor ? 'monitor connection' : 'filter link';
		my $name = $client ? 'dev.koushamad.preen.helper'
			: $monitor ? 'dev.koushamad.preen.helper.monitor' : 'dev.koushamad.preen.helper.network';
		my @xbad = grep { !$allowed{$_} } @xtokens;
		say_fail("XPC or code-signing names in $f that the $who may not use:\n" . block(@xbad)) if @xbad;
		my $nmake = count_in(qr/xpc_connection_create_mach_service\(/, $joined);
		my $gmake = count_in(qr/xpc_connection_create_mach_service\(Self\.service,[A-Za-z]+,UInt64\(XPC_CONNECTION_MACH_SERVICE_PRIVILEGED\)\)/, $joined);
		say_fail("the connection in $f is not made once, with the one service name and the privileged flag")
			unless $nmake == 1 && $gmake == 1;
		my $sdecl = block(map { (my $l = $_) =~ s/\A$S+//; $l } grep { /(?:let|var) service(?:[^$W]|\z)/ } @lines);
		say_fail("service in $f is not declared once with the one name:\n$sdecl")
			unless $sdecl eq "static let service=\"$name\"";
		my $nres = count_in(qr/xpc_connection_resume\(/, $joined);
		my $pa = index($joined, 'xpc_connection_set_peer_code_signing_requirement(');
		my $pb = index($joined, 'xpc_connection_resume(');
		say_fail("the requirement is not set before the one resume in $f")
			if $pa < 0 || $pb < 0 || $nres != 1 || $pa >= $pb;
		my $ximp = grep { $_ eq 'import XPC' } @lines;
		say_fail("import XPC appears $ximp times in $f, expected once") unless $ximp == 1;
		# The app's requirement has its own tests. The monitor's and the filter's
		# have none, so the text is held here, with the line that stops on a refusal.
		if ($monitor || $netlink) {
			(my $flat = $jcode) =~ s/$S+/ /g;
			my $text = <<'SWIFT';
private static func requirement(team: String) -> String { "identifier \"\(identifier)\"" + " and anchor apple generic" + " and certificate 1[field.1.2.840.113635.100.6.2.6]" + " and certificate leaf[field.1.2.840.113635.100.6.1.13]" + " and certificate leaf[subject.OU] = \"\(team)\"" }
SWIFT
			$text =~ s/\n\z//;
			say_fail("the requirement text in $f is not the one for the helper") if index($flat, $text) < 0;
			my $idecl = block(map { (my $l = $_) =~ s/\A$S+//; $l } grep { /(?:let|var) identifier(?:[^$W]|\z)/ } @lines);
			say_fail("identifier in $f is not declared once with the helper's:\n$idecl")
				unless $idecl eq 'static let identifier="dev.koushamad.preen.helper"';
			my $rdecl = block(map { (my $l = $_) =~ s/\A$S+//; $l } grep { /(?:let|var) requirement(?:[^$W]|\z)/ } @lines);
			say_fail("the requirement in $f does not come from the one function:\n$rdecl")
				unless $rdecl eq 'let requirement=Self.requirement(team:team)';
			my $stop = count_in(qr/guard xpc_connection_set_peer_code_signing_requirement\(made,requirement\)==0 else\{/, $joined);
			say_fail("a refused requirement does not stop the connection in $f") unless $stop == 1;
		}
	} elsif ($f eq "$src/PreenFilter/CodeReader.swift") {
		# The network filter reads the signature of running code here, and nothing else.
		my %allowed = map { $_ => 1 } qw(SecCode SecStaticCode SecCodeCopyGuestWithAttributes SecCodeCheckValidity
			SecCodeCopyStaticCode SecCodeCopySigningInformation kSecCodeInfoIdentifier kSecCodeInfoMainExecutable
			kSecCodeInfoTeamIdentifier kSecCodeInfoUnique);
		my @xbad = grep { !$allowed{$_} } @xtokens;
		say_fail("XPC or code-signing names in $f that the code reader may not use:\n" . block(@xbad)) if @xbad;
		say_fail("import XPC in $f") if @ximport;
		# Code is found by audit token only: a process number can be given to another program.
		my @guest = grep { $_ ne 'kSecGuestAttributeAudit' } $jcode =~ /(kSecGuestAttribute[$W]*)/g;
		say_fail("code found by something other than its audit token in $f:\n" . block(@guest)) if @guest;
		# "anchor apple" is Apple's own code. "anchor apple generic" takes in every developer's.
		my $own = count_in(qr/apple:intact&&meets\(code,"anchor apple"\)/, $joined);
		say_fail("Apple's own code is not asked for with \"anchor apple\" in $f") unless $own == 1;
		# No test can run this file, so the line that lets a team count is held here.
		my $proof = count_in(qr/teamProven:intact&&\(team\.flatMap\(teamRequirement\)\.map\{meets\(code,\$0\)\}\?\?false\),/, $joined);
		say_fail("a team counts without Apple's chain vouching for it in $f") unless $proof == 1;
	} else {
		say_fail("XPC or code-signing names outside PreenKit/HelperClient.swift and PreenMonitor/HelperConnection.swift in $f:\n" . block(@xtokens)) if @xtokens;
		say_fail("import XPC outside PreenKit/HelperClient.swift and PreenMonitor/HelperConnection.swift in $f") if @ximport;
	}

	network_filter($f, \@code, $jcode, $joined);
}

# The window's one file for the filter: the same requests as the monitor's, for the filter's one
# identifier, and a filter of sockets alone.
sub filter_service {
	my ($f, $lines, $joined) = @_;
	for my $import (qw(SystemExtensions NetworkExtension)) {
		my $n = grep { $_ eq "import $import" } @$lines;
		say_fail("import $import appears $n times in $f, expected once") unless $n == 1;
		say_fail("another import of $import in $f")
			unless count_in(qr/(?:\A|[^$W])import$S*(?:[$W]+$S+)?$import(?=[^$W]|\z)/, $joined) <= 1;
	}
	for my $kind (qw(activationRequest deactivationRequest propertiesRequest)) {
		my $all = count_in(qr/(?:\A|[^$W])$kind/, $joined);
		my $good = count_in(qr/OSSystemExtensionRequest\.$kind\(forExtensionWithIdentifier:Self\.identifier,/, $joined);
		say_fail("$kind in $f is not made once at most, for the one identifier") unless $all == $good && $all <= 1;
	}
	my $decl = block(map { (my $l = $_) =~ s/\A$S+//; $l } grep { /(?:let|var) identifier(?:[^$W]|\z)/ } @$lines);
	say_fail("identifier in $f is not declared once with the filter's:\n$decl")
		unless $decl eq 'static let identifier="dev.koushamad.preen.network"';
	for my $pair (['filterSockets', 'true'], ['filterPackets', 'false'], ['filterDataProviderBundleIdentifier', 'Self\.identifier']) {
		my ($name, $value) = @$pair;
		my $all = count_in(qr/(?:\A|[^$W])$name(?:[^$W]|\z)/, $joined);
		my $good = count_in(qr/\.$name=$value(?:[^$W.]|\z)/, $joined);
		say_fail("$name in $f is not set once") unless $all == 1 && $good == 1;
	}
	my @other = grep { !m{\A[0-9]+:$S*//} }
		numbered(qr/(?:\A|[^$W])(?:NEVPN|NEAppProxy|NETunnel|NEPacket|NEDNS|NEHotspot|NEAppPush|NERelay|filterPacketProvider)[$W]*/, $lines);
	say_fail("another part of the network framework in $f:\n" . block(@other)) if @other;
}

# The network filter: its decisions with Foundation alone, and each file of the extension with the
# frameworks its job needs. Neither writes a file, starts a program or opens a connection of its own.
sub network_filter {
	my ($f, $code, $jcode, $joined) = @_;
	my %frameworks = (
		'main.swift' => [qw(Foundation NetworkExtension)],
		'FilterProvider.swift' => [qw(Foundation Network NetworkExtension PreenFilterCore os)],
		'CodeReader.swift' => [qw(Foundation PreenFilterCore Security os)],
		'HelperLink.swift' => [qw(Foundation PreenFilterCore Security XPC os)],
	);
	my $core = index($f, "$src/PreenFilterCore/") == 0;
	my $extension = index($f, "$src/PreenFilter/") == 0;
	my $file = $extension ? substr($f, length("$src/PreenFilter/")) : '';

	unless ($f eq "$src/PreenKit/FilterService.swift" || ($extension && ($file eq 'main.swift' || $file eq 'FilterProvider.swift'))) {
		my @ne = numbered(qr/(?:\A|[^$W])import(?:[^$W]|\z).*(?:\A|[^$W])NetworkExtension(?:[^$W]|\z)/, $code);
		say_fail("NetworkExtension imported outside the network filter's extension in $f:\n" . block(@ne)) if @ne;
		say_fail("NetworkExtension imported, split over lines, outside the network filter's extension in $f")
			if $jcode =~ /(?:\A|[^$W])import$S+(?:[$W]+$S+)?NetworkExtension(?:[^$W]|\z)/;
	}
	return unless $core || $extension;

	say_fail("a file the network filter's rules do not name: $f") if $extension && !$frameworks{$file};
	my %may = map { $_ => 1 } $core ? ('Foundation') : @{ $frameworks{$file} || [] };
	my $plain = 0;
	for my $line (grep { /(?:\A|[^$W])import(?:[^$W]|\z)/ } @$code) {
		if ($line =~ /\Aimport ([$W]+)$S*\z/ && $may{$1}) { $plain++ }
		else { say_fail("an import that $f may not have: $line") }
	}
	say_fail("an import split over lines or behind other text in $f")
		unless count_in(qr/(?:\A|[^$W])import(?=[^$W]|\z)/, $jcode) == $plain;

	my $banned = qr/(?:\A|[^$W])(?:(?:socket|connect|bind|listen|accept|write|print|fputs)$S*\(|(?:sendto|sendmsg|recvfrom|getaddrinfo|fwrite|pwrite|writev|NSLog|Process|FileManager|FileHandle|OutputStream|OutputFileStream|UserDefaults|URLSession|CFSocket[$W]*|CFStream[$W]*|NWConnection|NWListener|NWBrowser|NWPathMonitor|NWParameters)(?:[^$W]|\z))/;
	my @hits = numbered($banned, $code);
	if (@hits) {
		say_fail("a way to write, start or connect in $f:\n" . block(@hits));
	} elsif ($jcode =~ $banned) {
		say_fail("a way to write, start or connect, split over lines, in $f");
	}
}

local $/ = "\0";
my @files = <STDIN>;
chomp @files;
undef $/;
my $count = 0;
for my $f (@files) {
	$count++;
	my ($fh, $text);
	unless (open($fh, '<:raw', $f) && defined($text = <$fh>) && close($fh)) {
		say_fail("could not read $f");
		next;
	}
	# A file that is not plain UTF-8 text is refused, and still checked.
	my $copy = $text;
	say_fail("could not read $f") if !utf8::decode($copy) || index($text, "\0") >= 0;
	# Swift ends a line at a lone carriage return, this check does not: code
	# after `//` and one would run and be read as a comment.
	say_fail("a carriage return that ends no line in $f") if $text =~ /\r(?!\n)/;
	check($f, $text);
	(my $wide = $text) =~ s/$WIDE/ /g;
	check($f, $wide) if $wide ne $text;
}
say_fail("no Swift files under $src") unless $count;
exit($failed ? 3 : 0);
