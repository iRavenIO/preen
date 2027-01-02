# Changelog

## 0.18.0

- Updates of other apps: Preen can install them by itself once a day. It is off until you turn it on. An app that is
  closed is updated at once. For an open app you get a message with "Quit and Install" and "Later"; without an answer it
  is updated when you quit it, or after a restart of the Mac. No app is closed by force, and major upgrades are only
  shown. Single apps can be left out, and the page Updates lists what was done.
- Apps built with Electron can be updated too. The new app must be signed by the same developer, be accepted by
  Gatekeeper and be newer. For apps of the App Store, Preen opens its page Updates and says whether it updates by itself.
- The last page of the first setup offers the daily updates.
- Preen updates itself: in the same daily run, or with "Check for Preen" on the page Updates, it gets its newest release
  from GitHub. It installs only a package that is signed by Preen's developer, notarised by Apple and newer. This needs
  the helper; without it Preen shows you the checked package. If a new version does not start, the old one comes back.

## 0.17.0

- Icons of apps: the window no longer waits for macOS when it draws one. Until the icon is there, a letter stands in.
- Tick boxes: the space bar on a box that has the keyboard focus ticks it. Before, the key could end in an error of macOS.
- Account: a person whose password was set by somebody else chooses an own one in Preen while signing in.
- Updates of other apps: when Preen could not write in its log that it opened the app again, the result says so.
- Overview: items that are left alone for another reason, such as the keep list, are no longer shown as items "whose app
  Preen could not check". They have a line of their own.
- Agents: harmless commands such as `terraform workspace new destroy`, `terraform destroy -help` and `npm run publish` no
  longer give a warning.
- Agents: the page Activity now follows what an agent does within about 2 seconds. Before, it could be 15 seconds behind.
- Command line: for files that share their space with a copy, `preen clean files` no longer says that their whole size is
  freed.
- Duplicates: the count of what is still to be read ends at zero. Before, it could stop at a number.
- Folder sizes: several folders are read at the same time, so a large home folder is measured sooner.
- Menu bar: the network speed no longer counts the traffic of a VPN twice. While the Mac charges, the panel says how long
  until the battery is full. The line on the battery's condition is gone: macOS 27 no longer tells it to apps.
- Privacy: a scan of the recent items is much faster when many apps keep such a list.

## 0.16.8

- An app update, or the list of updates, whose download was cut off by a time limit or a cancel is reported as stopped.
  Before, a list that was cut off could be read as if it were complete.
- When you pause an agent, Preen waits up to three seconds until every program of it has really stopped. Before, a
  program that had not stopped yet could start another one, which then went on running.
- The agent log no longer takes a late answer of the helper as the answer to a newer question.

## 0.16.7

- 0.16.6 was never published. This version brings everything that was planned for it.
- The setup leads you through everything Preen can use: Full Disk Access, the helper, real-time protection, the network
  filter and notifications. You can sign in or register there, and leave out any step.
- The window always opens on the Overview. Groups are open at first.
- Preen quits only after it asked, while a change to your Mac is running.
- A damaged line in the log no longer hides what can be put back.
- Malware: only the findings you ticked are acted on.
- `preen log` says which update or maintenance task was started and never ended.
- Folders that may hold the only copy of your work are never ticked or deleted.
- The age of a folder is that of its newest file. What a scan could not read is said.
- A hidden app is listed and never removed.
- More places where apps keep data that cannot be fetched again are protected.
- A plan also grows old while the Mac sleeps.
- A reset or uninstall never resets the permissions of another installed copy of the app.
- With Delete Permanently, a folder that changed after the scan goes to the Trash instead.
- A failed move to the Trash says its reason more clearly.
- When something in the Trash was swapped while the helper worked, it puts nothing back and says so.
- The helper respects access lists, and no longer stops a daemon that is not loaded.
- The helper limits what it keeps for the app and the agents. A cut network stays cut when the program starts another.
- The firewall keeps your rules when its file goes missing or is damaged, and turning it off always stops the blocking. When another program turns off or replaces the rules of macOS, the page says so and marks nothing as blocked. A block of incoming connections no longer stops the answers to what your Mac opens itself.
- Malware: a program over 64 MB is no longer called clean when only its first part could be checked. Preen says that it was not checked in full.
- Command line: nothing typed before a question answers it, and Ctrl-C at a question stops at once and removes nothing.

## 0.16.5

- The world map is back in Network and Firewall, without an account. The countries and the list against phishing are in the app again.
- After an update Preen puts its new helper in place by itself. Firewall says that the helper is starting, not that it is missing.
- "Open System Settings" for real-time protection and for the network filter opens the very switch that macOS asks about.
- Watching AI agents takes an eighth of the processor time it took.
- The places of the system are read to the end. Before, the last items of the helper's scan could get lost; then Extensions said
  "The system places could not be scanned", and Junk Files that no app was offered to the administrator part.
- The list of installed apps is read four apps at a time, so permissions and an uninstall start sooner.
- A session of an agent that begins with a pasted text shows the text as its title.
- Clearer lines: when the server has no newer data, and when nothing was blocked since the helper started, and which group empty items were left out of.

## 0.16.4

- "Sign in" at the foot of the sidebar opens a window for it. In Settings the account comes first.
- The app talks to Preen's server alone. The address of a server, chosen in Settings or set by a company, counts only in a build
  made for companies (`make app SERVER_CHOICE=1`).

## 0.16.3

- A sign-in is kept. Before, macOS did not let the signed app store it, and signing in ended with a message about the Keychain.

## 0.16.2

The first version for everybody to download. A preview, signed and notarized.

- The account has a fixed place at the foot of the sidebar: "Sign in", or your address. It opens Settings.
- Preen writes far less to the disk while AI agents work. Before, it could write several gigabytes on a busy day.

## 0.16.1

- Sign-in works over HTTP/3. Before, the app could take a good answer of the server as incomplete and stop.

## 0.16.0

A preview. The app offers an account when its server answers.

Account and server
- Preen works without an account. With one it gets all its data and looks for newer data every day.
- Make an account, sign in, sign out and delete the account in Preen's own screens. A server decides which ways to sign in there are.
- Choose another server in Settings, or let your company set it.

Data
- Updates has a page for Preen's own data: each kind with its version, its date and where it is from, and what this Mac does not have yet.
- Malware rules, agent rules, the lists against malware and cryptomining and the table of cities are built in. Countries, the map and the other lists
  come with an account. Until then the pages say what is missing. The blocks for phishing, North Korea and Iran wait for their data.
- A damaged data file is called damaged, not missing.

## 0.15.0

A preview, signed and notarized. Nobody has tried a rule for one app with the running network filter yet.

- A firewall rule can be for one app only: block a site, an address or a port for that app and leave the others alone. It needs the network filter.
- Folder sizes shows how full the disk is and how much of it the folder takes.

## 0.14.0

A preview, signed and notarized. It holds real-time protection and the network filter. macOS starts each of them only
after you allow it in System Settings. Nobody has seen either of them run yet.

Agents
- The page and its background work use much less processor time.
- The rules for dangerous actions are signed data, so they can be renewed without a new version of the app.
- The check of agent settings also reads opencode and aider. Letters that only look like Latin ones do not hide a command.
- The copies that plugin marketplaces keep are not checked yet.

Firewall and Network
- The rules load when the disk is full. A damaged rule file is replaced by the last good copy.
- Preen asks macOS whether its packet filter is on. When something else turned it off, the page says so.
- Your own lists can be added, removed and switched on the command line. Names with letters outside ASCII work.
- The map zooms further and shows cities. Rows show the icon of the app.

Cleaning
- Folder sizes: tick folders and move them to the Trash, with a yes for each run and a reason for each folder that stayed.
- Deleting permanently counts everything that is lost for good in its question, the emptied Trash included.
- An app that Preen closed for a clean is opened again at the next start if the clean was cut off.
- The profiles of Edge, Brave, Arc, Vivaldi, Opera and the test versions of Chromium browsers are protected as Chrome's.
- A scan of the system places that runs out of time keeps what it found and says it is not whole.

Malware
- A held file that was moved or renamed is found again and shown, with Keep and Take Off the List.
- The search with the malware rules does less work and rests while the Mac is busy.

Window
- Corrections of the new look on the first half of the pages, and plainer words in questions, alerts and reports.
- Return never answers a question with the choice that lets something run or through.

Not in this version, or not tried
- "Account and updates" is built and hidden: there is no server yet.

## 0.13.0

A preview, built from source. It is signed for this Mac only and not notarized. Versions 0.5 to 0.12 were marks
in git; all that came since 0.4.0 is listed here.

New look
- Every page, question, sheet and notice is in the iRaven look, light and dark, with the raven as icon. The window
  goes down to 760 by 560.
- Lists have search and sort in one place, and a row opens on a press anywhere.

AI agents
- New page, Agents: what the coding agents on this Mac did, with sessions, a timeline, tokens and cost, files,
  programs and the network, and one log over all of them.
- A message at the top of the screen when an agent does something dangerous: Skip, Pause or Stop.
- Hold the files a session made in quarantine and put them back. Cut the network of a session (needs the network
  filter, which this build does not have).
- What each agent may do: its tool servers, hooks and permissions.
- `preen agents` gives the same on the command line.

Malware
- "Check a File…" checks one file, folder or app, by the button or by a drop. `preen protect scan <path>` does the same.
- Preen's own rules for what malware does, and hashes of known macOS malware from two open sources.
- Another file at the path of a finding is never moved or deleted. A file that is gone or was replaced is said so.
- A Safari extension for all users that did not change is no longer refused.

Protection data
- The engine and the root helper can take newer signed rules without a new version of the app. Nothing fetches them yet.

Wi-Fi and Privacy
- Forget saved Wi-Fi networks, and clean browser histories and lists of recent items.

Known not to work, or not tried
- Real-time protection and the network filter are not in this build: they need signing profiles.
- Signing in and fetching newer protection data wait for the server.
- The parts that act as administrator, and most parts named below, have not been run on a real Mac.

Window
- The Malware page lists the files you chose to keep, with "Stop Keeping".
- When the firewall's rules cannot be read, Preen says so, in an alert and on the Firewall page.
- "Clear History…" asks for Touch ID or your password when the helper records.
- The scheduled size check leaves a scan alone once you changed its ticks.
- Blocked requests of an earlier day show the day, and a log row names a rule by what it blocks.
- Large Files and Duplicates rows offer "Show in Finder".
- The list of apps keeps its place while a plan is made.
- Quarantine dates use the time zone of your Mac.

Engine
- A harmful file for all users that a launch agent starts can be moved to quarantine. Its startup item stays and
  starts nothing.
- No Protection scan or run starts while files are put back from quarantine.
- One faulty list of recent items no longer hides the others.
- The check of AI agent files reads the tool files of installed plugins, and the files of aider and opencode.
- `--dup-group` without the files module gives a message that names it.

Network filter
- The Firewall screen has a part "Network filter" that turns the filter on and off and says its state.
- A rule for an app that waits for the filter says so, with a button that leads to the switch.
- A switch, "Ask before an app connects". While it is on and Preen is open, a new connection of an app with no
  rule waits, and a panel under the menu bar icon asks: Block or Allow until the app quits, or Always, which
  makes a rule and asks for Touch ID or your password.
- Fixed: the switch "Internet" of an app sent a rule that the firewall always refused.
- With the menu bar icon off, or without an administrator account, strict mode still asks.
- A question about a connection from outside says so, and "Always" makes a rule for that direction.
- A question takes the place of a blocked site's panel, and the panel says how many more apps wait.
- An update of Preen replaces a filter that is on. Removing the helper turns the filter off first.
- Fixed: the switch "Internet" of an app no longer counts a rule that is turned off, and says which
  direction is blocked.
- `preen firewall status` says how many rules are for apps and that the network filter applies them, not pf.
- It needs a signed build with the filter inside. This build has neither, and it has never run.

Network
- A switch, "Record network history", on the Network page. It is on unless you turn it off.
- Off: nothing new is written, blocked requests included. The live map still works. What is recorded stays
  until "Clear History…".
- With the administrator helper the choice holds for every account, and changing it asks for Touch ID or
  your password. An older helper has to be updated first.
- It has not been run on a real Mac.

Updates of other apps
- `preen updates` lists newer versions of your apps, from the feed each app names. It installs nothing.
- It asks the server of each app only when you run it. The server sees your internet address.
- The window has a page, Updates, in Speed. It checks when you press its button, and updates one app
  at a time after your yes. The old version goes to the Trash.
- On a Mac with a proxy nothing is asked. The developer's limits in a feed count, and a newer version that
  Preen cannot install is named.
- It has not been run on a real Mac.

Large Files
- Folder sizes have a map: squares sized by the space each item takes. Click a folder to go in. The list is
  still there, and Preen remembers which one you chose.
- An item of the map or the list can be shown in the Finder.
- Persian names and joined emoji are now shown as they are, not with question marks.
- It has not been run on a real Mac.

Extensions
- New page in the window, in Space: plug-ins, the extensions of apps and the extensions of browsers.
- A plug-in you pick goes to the Trash. Plug-ins for all accounts need the administrator helper.
- Extensions of apps can be turned off and on. Those of browsers are listed only.
- An extension you never chose about is not shown as on. A plug-in that is never removed says why.
  A long or unreadable name no longer empties the list.
- It has not been run on a real Mac.

Maintenance
- New page in the window, in Speed: flush the DNS cache, build the Spotlight index again, rebuild Launch
  Services, and delete Time Machine local snapshots that you pick.
- DNS, Spotlight and snapshots need the administrator helper, and ask for Touch ID or your password first.
- It has not been run on a real Mac.

## 0.4.0

Real-time protection
- New: Preen Monitor checks a program before it runs, and files when they are written, moved or cloned into the
  places the Protection scan looks. A file that the rules know as malware does not start and does not open. You
  choose Quarantine, Delete or Keep on the Protection page. Quarantine and Delete stop the program first.
- A program that started before its check ended is named as such, never as stopped.
- Kept files are listed, and each Keep can be taken back, also after a restart.
- Files that wait for your choice are still listed after a restart, and after you turn protection off.
- No released copy contains it yet. It needs a signing profile from Apple that the released builds do not have.
  It has never run against real macOS events.
- It needs the administrator helper, your approval in System Settings and Full Disk Access for Preen Monitor.
- When no answer comes within 2 seconds, the program is let through and checked afterwards.
- Remove Helper turns real-time protection off first. If it cannot, the helper stays and Preen says why.

Protection
- Before the helper moves or deletes something you chose on the Protection page, Preen asks for Touch ID or
  your password.

Menu bar
- The Trash size is read again when the panel is closed and opened quickly.

## 0.3.6

Ticking a group
- A group's tick now ticks every row you could tick one by one, also rows of an open app and rows marked
  "Asks first". Before, such a group's tick did nothing.
- Preen itself still never ticks those rows after a scan or in the Overview.

Startup, Reset list
- When macOS does not allow the reset, Preen now says so in a quiet line: nothing changed, and you can turn
  the items off in System Settings, Login Items. Before, it showed a warning that the reset may be partly done.
- After such a refusal the Reset list button is not offered again until Preen is opened again.
- A broken item that Preen cannot remove now says that you can turn it off in Login Items.

## 0.3.5

Cleaning an app that is open
- A row of an app that is open can now be cleaned. The confirmation names the open apps.
- Preen asks each app to quit, the way Quit in the Dock does. Then it cleans and opens the apps again. It opens
  them again also when the clean failed or was stopped.
- Preen never forces an app to quit. An app that does not quit keeps its items, and the report says so.
- Command-line tools and background helpers are not stopped. Their rows say why.
- The command line is unchanged.
- `preen log` shows these quits as quits to clean, and shows each reopen.

Touch ID and password
- After Touch ID or your password, Preen does not ask again for one minute.
- Sleep, screen sleep, a lock and quitting Preen end the minute.
- Every confirmation is still asked.

## 0.3.4

Licence
- Preen is open source under the Apache License 2.0.

Menu bar
- The panel draws a disk bar, names the disk total and shows what Preen can free.
- The icon shows a figure beside it and a dot while an alert is on. The figure stays current and is hidden
  when it is out of date. The panel also shows the network speed and the number of connected apps.
- Alerts for a firewall whose rules could not be loaded and for a large Trash. Each row opens its screen.
- Preen takes no reading while the Mac sleeps or is locked.
- Preen's own login item is locked in Startup.

Cleaning and Files
- A single copy that a duplicate group needs stays unticked, as the plan refuses it.
- A group keeps its other items when one of its folders cannot be read, and the access help names partly read groups.
- The button for deleting permanently turns on late, and the choice ends after each run.
- Folder sizes count a folder's own blocks, and `preen sizes` shows a progress line.

Protection
- A finding that root owns is checked again before Preen acts, and it goes to quarantine, not the Trash.
- The quarantine is listed in the window, for yours and the helper's, and an entry can be put back.
- Protection waits while a real run is on, and a plan that is out of date says so in plain words.

Firewall
- It stays on across restarts, and a timed allow ends on time.
- Name servers (a VPN's too) and software update hosts stay reachable.
- A narrower port rule takes effect. Cut lines name the rules that lost addresses and say address ranges.
- Public suffixes stay out of block rules. Every list that blocks a site is named.
- Changes take effect while a scan or a run goes on.
- Lists are read again only when they changed, and city searches are faster.

Network
- The map draws blocked places as the engine sends them. A connection counts as blocked exactly when the firewall drops it.
- The network speed stays right on fast links, and traffic on a tagged network (VLAN) is counted.
- History reads on past an empty page and no longer mixes up stores.

Overview and the window
- A part scan ends before any run starts, and a module's own Scan Again marks its Overview part out of date.
- Applications opens from Startup with the Overview's result.
- A failed memory read shows a failure. Stopped scans say Stopped.

## 0.3.3

- Firewall, group switches: a group with some lists on and some off no longer looks off. Its switch stays on
  and turns amber. A click on an amber or off switch turns every list of the group on.
- Firewall, Ask to allow: Ask is now a switch of its own beside the Block switch, on each group, each list and
  each block rule. A group's Ask switch is amber when Ask is on for only some of its lists. The menu item and
  the word "asks" are gone.
- Firewall, asking at once: the panel that asks about a blocked site now opens about a second after the block,
  not several seconds later. Preen asks again when the same site is blocked again later (at most once a minute
  per site). Before, a site was asked about only once until Preen started anew.
- Virtual Machines, new group "AI assistants": the image files of the Claude app's sandbox machine and the
  Claude Code versions the Claude app keeps are listed with their sizes. Nothing is ticked beforehand, each
  goes to the Trash, and Claude downloads them again when it needs them. The session disk of the machine is
  never offered, because it holds the person's own sessions.
- Junk files: the web caches of the Claude app are cleaned with the other caches.
- Firewall: under the allow switch of an allow rule or an allow list the word is "Allow".

## 0.3.2

The first version with Protection, the Firewall and the Network screen. 0.3.0 and 0.3.1 were not published.

- Protection: a scan for malware and adware in startup items, running programs, login items, browser
  extensions and the folders where such files land. A finding can be put in quarantine, removed or kept. A scan
  can run on a schedule. A login item that is a bundle is judged by the bundle's signature.
- Firewall: on by default once the helper runs, with the security lists (malware, phishing, cryptomining) and
  the geography lists (North Korea, Iran). Other lists by category (ads and trackers, content), own lists to
  block or allow with import and export, rules for a domain, an address, a country or a city, and a switch per
  rule. Every blocked request is recorded and shown with the list or rule that blocked it.
- Timed allow: a blocked site can be allowed for 30 minutes to 24 hours after Touch ID or the password. The
  rule ends by itself.
- Ask before a site stays blocked: when a browser is blocked from a site of a Content list, a panel opens under
  Preen's menu bar item with Deny and Allow. The Ask choice can be set for a category, a list, a rule or a name.
- The names of a list can be opened and searched, and one name can be let through.
- Network: a live world map with city points, a card per app with destinations and sizes, the history of past
  requests, "Clear History…", and the "Internet" switch. Blocked places and requests are red.
- Overview: it also runs the malware scan and the large files scan, ends only when every step has ended, and
  has a Network card.
- Files: the Downloads review, duplicate files and folder sizes. More to clean: Mail attachments, unused
  language files, broken preference files and Photos caches.
- Menu bar: CPU, battery, network and Trash tiles, and a notice when the disk is nearly full or memory is short.
- Every page opens one way: a page that needs a scan shows its start page, a page that reads by itself shows
  "Loading" first.
- Long lists load in pages of 200 as you scroll: the names of a list (up to 2,000, then search), the firewall
  log and the recorded requests of an app. The first read shows a loading state, not an empty list.

Limits: pf blocks an address, so a name on shared hosting can block every site at that address. An `app` rule
and the "Internet" switch are saved and say "Needs the network filter"; nothing is blocked for them yet.
Not yet run on a real Mac: the firewall against the real packet filter.

## 0.2.2

- Preen opens at login. The first time it runs from Applications it turns on "Open Preen at login" once;
  after that only the switch in Settings changes it. At a login launch only the menu bar item opens.
- A new icon: the iRaven raven, mirrored, in the Dock, the window and the menu bar.

## 0.2.1

Fixes after the first run of 0.2.0 on a real Mac (macOS 27.2.1).

- Uninstall: an app that root owns is never sent to the Finder, which cannot ask for a password here. Without the
  helper's part of the scan the app is listed with its size and says "an administrator must remove this app".
- The helper: a helper that is ready stays ready while its state is read again. Before, each return to Preen's
  window told the engine for a moment that the helper was gone, which took the administrator's part out of a
  running scan and started a new scan. Once the helper is approved, every scan includes its part.
- A command the window shows for the Terminal names the engine by its full path inside the app; the package
  installs no `preen` command. With a ready helper no command is shown for a system file a gone app left.
- Uninstall: nothing of an app's data or settings is touched before its bundle is in the Trash. When the bundle
  does not move, its files and permissions are left alone, and the result names the jobs that were stopped.
- Uninstall: a permission reset that macOS took and Preen could not check is no longer called "reset".
- Startup: after a stop, Preen waits up to 25 seconds for launchd to drop the job before it says what happened.
- Startup: a daemon whose program is reached through a link can be judged and switched off. Preen does not switch
  such a daemon on again when its program is not the system's own, and says so before the switch off.
- Startup: one row for a login item that macOS reports twice; the list is read again after every change.
- Permissions: the privacy databases are reached without reading the folders macOS closes on macOS 27. When macOS
  still refuses, the row says "macOS keeps this list to itself on this version" instead of asking for Full Disk
  Access. `preen doctor` names the place, the step that failed and the error.
- The result of a run says each fact once.
- Run on a real Mac (macOS 27.2.1): the reading of the privacy permissions, the list of apps with the helper on,
  and the helper's state while the window comes and goes. Not yet run there: a real uninstall of an app that root
  owns and the startup changes.

## 0.2.0

- Permissions: Preen finds your own privacy choices on macOS 27, where macOS moved them. A new group lists the
  leftover permissions of apps and tools that are gone, and the command line tools that hold permissions.
- Startup: with the helper, the launch daemons and agents of the whole Mac. A daemon can be switched off and on, a
  broken item removed and restored. Each item says who signed its program and what it may do.
- Uninstall: with the helper, apps that need an administrator (owned by the system, iPhone and iPad apps, apps with
  launch daemons and helper tools), with their files under `/Library`. Their daemons are stopped first. A restored
  app is checked for its signature.
- Apps that macOS keeps, such as Safari, are listed with the reason and never offered.
- A calm window: a warning look only where data could be lost or a failure changed the Mac; a smallest window size
  of 900 by 600; pages scroll up and down only, with no scroll bar.
- Fixed: on macOS 26 the window stopped right after the first scan (the Overview's columns).
- The installer and the disk image: readable labels in the disk image, a clearer first and last page in the
  installer, and a setup that ticks each step as soon as it is done.
- None of the new features has been run on a real Mac yet.

## 0.1.1

- An installer package and a first-run setup with two steps: Full Disk Access and the administrator
  helper.

## 0.1.0

- The first preview: the window app and the command line, with the administrator helper.
