	return writeFileAtomic(stampPath, []byte(wantStamp))
}

// On a watch the system application is Carousel, and the daemons that keep a phone in
// touch with its watch are the watch's own: they stay.
var watchKeepLabels = map[string]bool{
	"com.apple.Carousel": true,
}
var watchOwnLabels = map[string]bool{
	"com.apple.nanoprefsyncd.2":            true,
	"com.apple.wcd":                        true,
	"com.apple.pairedsyncd":                true,
	"com.apple.bulletindistributord":       true,
	"com.apple.nanophone":                  true,
	"com.apple.companioninferenceserviced": true,
	"com.apple.nanotimekitcompaniond":      true,
	"com.apple.watchpresenced":             true,
}

// Disabled on a watch only: healthlited asserts the Mach timebase is the Apple chips' 125/3,
// and here the guest reads the host's counter, whose rate is the host's. locationd: a watch's
// registry has no motion sensors to serve (registry.go), and it was never run there, nor
// was passd.
var watchDisabledLabels = []string{
	"com.apple.deviceconfigurationd",
	"com.apple.DeviceConfigurationAgent",
	"com.apple.accessoryd",
	"com.apple.biomed",
	"com.apple.searchd",
	"com.apple.spotlight.IndexAgent",
	"com.apple.homed",
	"com.apple.rapportd",
	"com.apple.healthlited",
	"com.apple.locationd",
	"com.apple.passd",
}

// productName returns SystemVersion.plist's ProductName for root, or "" if unavailable.
func productName(root string) string {
	b, err := os.ReadFile(filepath.Join(root, "System/Library/CoreServices/SystemVersion.plist"))
	if err != nil {
		return ""
	}
	var sv struct{ ProductName string }
	if _, err := plist.Unmarshal(b, &sv); err != nil {
		return ""
	}
	return sv.ProductName
}

// isWatch says whether the root's firmware is watchOS (SystemVersion.plist's ProductName).
func isWatch(root string) bool { return productName(root) == "Watch OS" }

// isTV identifies tvOS from its SystemVersion.plist.
func isTV(root string) bool { return productName(root) == "Apple TVOS" }

// isMac says whether the root's firmware is macOS (SystemVersion.plist's ProductName).
func isMac(root string) bool { return productName(root) == "macOS" }

// disabledLabels are the labels disabled on the root's kind of device.
func disabledLabels(watch bool) []string {
	if !watch {
		return launchdDisabledLabels
	}
	var out []string
	for _, l := range launchdDisabledLabels {
		if !watchOwnLabels[l] {
			out = append(out, l)
		}
	}
	out = append(out, watchDisabledLabels...)
	return append(out, accountServiceLabels...)
}

func pruneLaunchdDoc(doc map[string]any) { pruneLaunchdDocWith(doc, false, true, false) }

func pruneLaunchdDocFor(doc map[string]any, watch bool) { pruneLaunchdDocWith(doc, watch, true, false) }

func pruneLaunchdDocWith(doc map[string]any, watch, appCryptex, tv bool) {
	if lds, ok := doc["LaunchDaemons"].(map[string]any); ok {
		disabled := map[string]bool{}
		for _, l := range disabledLabels(watch) {
			disabled[l] = true
		}
		for key, rawJob := range lds {
			job, ok := rawJob.(map[string]any)
			if !ok {
				continue
			}
			label, _ := job["Label"].(string)
			if launchdCoreKeepLabels[label] || launchdEagerLabels[label] || (watch && watchKeepLabels[label]) || (tv && (label == "com.apple.PineBoard" || label == "com.apple.BreadBoard")) {
				continue
			}
			if disabled[label] || (!watch && !appCryptex && strings.HasPrefix(jobProgram(job), appCryptexPrefix)) {
				delete(lds, key)
				continue
			}
			// Keep MachServices (and all other attributes) so user-facing daemons start on demand.
			if watch || !launchdStartupLabels[label] {
				delete(job, "RunAtLoad")
			}
			delete(job, "KeepAlive")
			// On iOS, weatherd relies on the firmware's XPC activity and background
			// URL session events to wake before Weather opens.
			if watch || label != "com.apple.weatherd" {
				delete(job, "LaunchEvents")
			}
			// registry.go strips filesystems:e-apfs so usermanagerd boots on the single Data
			// volume; spaceattributiond is the only daemon gated on filesystems:e-apfs, and
			// without it Settings > General > iPhone Storage fails with "Unable to load app
			// storage detail".
			if label == "com.apple.spaceattributiond" {
				delete(job, "_LimitLoadToDeviceTree")
			}
		}
	}
	if appex, ok := doc["AppExtensions"].(map[string]any); ok {
		for _, key := range launchdDisabledAppExtensions {
			delete(appex, key)
		}
	}
}

// GuestFiles installs the bundled daemons in /usr/libexec before launchd starts.
const installerJobKey = "/System/Library/LaunchDaemons/dev.idroid.installd.plist"
const dnsJobKey = "/System/Library/LaunchDaemons/dev.idroid.dns.plist"
const locationJobKey = "/System/Library/LaunchDaemons/dev.idroid.location.plist"
const mdnsJobKey = "/System/Library/LaunchDaemons/com.apple.mDNSResponder.plist"
const anisettedJobKey = "/System/Library/LaunchDaemons/com.redwood.anisetted.plist"

func installerJob() map[string]any {
	return map[string]any{
		"Label":            "dev.idroid.installd",
		"ProgramArguments": []any{"/usr/libexec/idroid-installd"},
		"UserName":         "root",
		"RunAtLoad":        true,
		"KeepAlive":        true,
		"ProcessType":      "Background",
	}
}

func anisettedJob() map[string]any {
	return map[string]any{
		"Label":            "com.redwood.anisetted",
		"ProgramArguments": []any{"/usr/libexec/redwood_anisetted"},
		"UserName":         "root",
		"RunAtLoad":        true,
		"KeepAlive":        true,
	}
}

func locationJob() map[string]any {
	return map[string]any{
		"Label":            "dev.idroid.location",
		"ProgramArguments": []any{"/usr/libexec/idroid-location"},
		"UserName":         "root",
		"RunAtLoad":        true,
		"KeepAlive":        map[string]any{"SuccessfulExit": false},
		"ProcessType":      "Background",
	}
}

// Bump whenever installerJob, locationJob, anisettedJob, or the DNS job definition changes.
const ownJobsStampVersion = "own-v2"

func ownJobsStamp(root string, st os.FileInfo) string {
	_, dnsErr := os.Stat(filepath.Join(root, "usr/libexec/idroid-dns"))
	_, aniErr := os.Stat(filepath.Join(root, "usr/libexec/redwood_anisetted"))
	_, locErr := os.Stat(filepath.Join(root, "usr/libexec/idroid-location"))
	var ino uint64
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		ino = sys.Ino
	}
	return fmt.Sprintf("%s dns=%t ani=%t loc=%t size=%d mtime=%d ino=%d\n",
		ownJobsStampVersion, dnsErr == nil, aniErr == nil, locErr == nil, st.Size(), st.ModTime().UnixNano(), ino)
}

// ensureOwnJobs puts iDroid's daemons into /System/Library/xpc/launchd.plist where they are
// missing or differ (`fwprep data`, and `fwprep job`, which the app runs before each boot).
// pruneLaunchdCache puts them in too when it makes the cache again from the firmware's.
func ensureOwnJobs(root string) error {
	if isWatch(root) || isTV(root) {
		return nil // iDroid's daemons are built for the phone's system
	}
	xpcDir := filepath.Join(root, "System/Library/xpc")
	cachePath := filepath.Join(xpcDir, "launchd.plist")
	st, err := os.Stat(cachePath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read launchd.plist: %w", err)
	}
	ownStampPath := filepath.Join(xpcDir, ".launchd.own")
	wantStamp := ownJobsStamp(root, st)
	if b, err := os.ReadFile(ownStampPath); err == nil && string(b) == wantStamp && validBinaryPlist(cachePath) {
		return nil
	}
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		return fmt.Errorf("read launchd.plist: %w", err)
	}
	var doc map[string]any
	if _, err := plist.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("unmarshal launchd.plist: %w", err)
	}
	lds, ok := doc["LaunchDaemons"].(map[string]any)
	if !ok {
		return fmt.Errorf("launchd.plist has no LaunchDaemons")
	}
	if ownJobs(root, lds) {
		out, err := plist.Marshal(doc, plist.BinaryFormat)
		if err != nil {
			return fmt.Errorf("marshal launchd.plist: %w", err)
		}
		if err := writeLaunchdCache(cachePath, out); err != nil {
			return err
		}
		if st, err = os.Stat(cachePath); err == nil {
			wantStamp = ownJobsStamp(root, st)
		}
	}
	_ = writeFileAtomic(ownStampPath, []byte(wantStamp))
	return nil
}

// ownJobs puts iDroid's jobs into a cache's LaunchDaemons: the installer always, the DNS
// stand-in and redwood_anisetted where their binaries are (mDNSResponder gives up its
// service to idroid-dns). Says whether anything changed.
func ownJobs(root string, lds map[string]any) bool {
	want := installerJob()
	changed := !reflect.DeepEqual(lds[installerJobKey], want)
	lds[installerJobKey] = want
	mdns, _ := lds[mdnsJobKey].(map[string]any)
	services, _ := mdns["MachServices"].(map[string]any)
	const service = "com.apple.dnssd.service"
	_, err := os.Stat(filepath.Join(root, "usr/libexec/idroid-dns"))
	if err == nil && services != nil {
		// Started with the system, not by its first DNS-SD request: libc's lookups reach
		// mDNSResponder through its own socket, and resolve only once idroid-dns has published
		// en0's service with its server (guest/dns/idroid-dns.c).
		job := map[string]any{
			"Label":            "dev.idroid.dns",
			"ProgramArguments": []any{"/usr/libexec/idroid-dns"},
			"UserName":         "mobile",
			"MachServices":     map[string]any{service: true},
			"RunAtLoad":        true,
			"KeepAlive":        true,
		}
		changed = changed || services[service] != nil || !reflect.DeepEqual(lds[dnsJobKey], job)
		delete(services, service)
		lds[dnsJobKey] = job
	} else if os.IsNotExist(err) && lds[dnsJobKey] != nil && services != nil {
		delete(lds, dnsJobKey)
		services[service] = true
		changed = true
	}
	_, anisetteErr := os.Stat(filepath.Join(root, "usr/libexec/redwood_anisetted"))
	if anisetteErr == nil {
		job := anisettedJob()
		changed = changed || !reflect.DeepEqual(lds[anisettedJobKey], job)
		lds[anisettedJobKey] = job
	} else if os.IsNotExist(anisetteErr) && lds[anisettedJobKey] != nil {
		delete(lds, anisettedJobKey)
		changed = true
	}
	// The location daemon (guest/location), where the app has put it there: it runs from the
	// start and is started again unless it ended by itself (an iOS without the interface it
	// uses).
	_, err = os.Stat(filepath.Join(root, "usr/libexec/idroid-location"))
	if err == nil {
		job := locationJob()
		changed = changed || !reflect.DeepEqual(lds[locationJobKey], job)
		lds[locationJobKey] = job
	} else if os.IsNotExist(err) && lds[locationJobKey] != nil {
		delete(lds, locationJobKey)
		changed = true
	}
	return changed
}

// Match kernel/identity.cpp: a phone root normally has no identity file.
// iPadOS also reports iPhone OS, so ProductName alone is insufficient.
func carPlayPhone(root string) bool {
	switch productName(root) {
	case "", "iPhone OS", "iOS":
	default:
		return false
	}
	b, err := os.ReadFile(filepath.Join(root, "System/Library/Caches/idroid", identityFile))
	if err != nil {
		return os.IsNotExist(err)
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if model, ok := strings.CutPrefix(line, "machine="); ok {
			return strings.HasPrefix(model, "iPhone")
		}
	}
	return false
}

func jobCmd(args []string) (result error) {
	fl := flag.NewFlagSet("job", flag.ExitOnError)
	root := fl.String("root", "", "the root")
	carPlay := fl.Bool("carplay", false, "restore the iPhone's CarPlay services on demand")
	packages := fl.Bool("packages", false, "register the launch daemons of the rootless bootstrap's packages")
	islandFill := fl.String("island-fill", "", "yes or no: draw the idle Dynamic Island pill in SpringBoard; empty: leave it")
	fl.Parse(args)
	if *root == "" || fl.NArg() != 0 {
		usage()
	}
	if *islandFill != "" && *islandFill != "yes" && *islandFill != "no" {
		usage()
	}
	// The TV has no phone helpers, IPA migration or phone-specific cache updates.
	if isTV(*root) {
		clearSetAside(*root)
		if err := disableDaemons(filepath.Join(*root, "private/var/db/com.apple.xpc.launchd"), false); err != nil {
			return err
		}
		if err := pruneLaunchdCache(*root); err != nil {
			return err
		}
		return refreshSoftPacga(*root, pacgaProbe)
	}
	// macOS has its own offline launchd pruning (pruneMacLaunchd) and no iOS guest daemons,
	// so `fwprep job` refreshes macOS launchd pruning, shared-cache patches, our Mac
	// jobs (after cache repairs, which may re-prune launchd from .orig), and the login
	// background and password hint for older roots.
	if isMac(*root) {
		// macOS's launchd has dirs_cleaner set aside /tmp, /var/run and /var/boot at every
		// boot as iOS's does, and nothing deletes them here either. First, so that no failure
		// of the jobs below keeps it from being done.
		clearSetAside(*root)
		if err := refreshMacLaunchd(*root); err != nil {
			return err
		}
		if err := refreshMacCachePatches(*root); err != nil {
			return err
		}
		if err := refreshSoftPacga(*root, pacgaProbe); err != nil {
			return err
		}
		if err := ensureMacGuestJobs(*root); err != nil {
			return err
		}
		if err := ensureMacDisplayOverride(*root); err != nil {
			return err
		}
		if err := enableMacApps(*root); err != nil {
			fmt.Fprintf(os.Stderr, "fwprep: cannot enable macOS Apps: %v\n", err)
		}
		// Like Wi-Fi on iOS: a damaged preferences file must not stop the boot.
		if err := syncMacEthernet(*root); err != nil {
			fmt.Fprintf(os.Stderr, "fwprep: cannot set macOS's Ethernet address: %v\n", err)
		}
		if err := refreshMacClickToShowDesktop(*root); err != nil {
			fmt.Fprintf(os.Stderr, "fwprep: cannot turn off click to show the desktop: %v\n", err)
		}
		if err := preferMacLoginJPEG(*root); err != nil {
			return err
		}
		if err := refreshMacLoginHint(*root); err != nil {
			return err
		}
		if err := refreshMacSetuidModes(*root); err != nil {
			return err
		}
		return refreshMacDefaultWallpaper(*root)
	}
	// A root prepared by an older fwprep gets this one's daemon lists without a firmware
	// install. The disabled overrides first, then the cache, which is made again from .orig
	// with iDroid's jobs in it and stamped only once written (pruneLaunchdCache does nothing
	// where the stamp is this version): a step that fails leaves the next run to finish it.
	// A broken staged bundle must not strand the independent launchd migration.
	// Packages' daemons go first where this boot is to have none (the setting off, a safe
	// boot), whatever fails after this: a boot meant to be without them must not start the
	// ones an earlier boot registered.
	var packagesErr error
	if !*packages {
		if packagesErr = syncPackageJobs(*root, false); packagesErr != nil {
			packagesErr = fmt.Errorf("the packages' launch daemons are still registered: %w", packagesErr)
		}
	}
	// Before what may fail and end this, too: the list of the daemons tweaks ask for is made
	// of the tweaks there are now, and a boot must not go by the one of an earlier boot.
	if err := syncTweakDaemons(*root, *packages && !isWatch(*root)); err != nil {
		fmt.Fprintf(os.Stderr, "fwprep: cannot list the daemons tweaks ask for: %v\n", err)
	}
	if !isWatch(*root) && *islandFill != "" {
		if err := syncSpringBoardIslandFill(*root, *islandFill == "yes"); err != nil {
			fmt.Fprintf(os.Stderr, "fwprep: cannot set Dynamic Island fill: %v\n", err)
		}
	}
	// The packages' IOKit services too, before what may fail: a boot without packages has
	// none, nor any of the firmware's jobs such a service brought back.
	restored, err := syncPackageServices(*root, *packages && !isWatch(*root))
	if err != nil {
		fmt.Fprintf(os.Stderr, "fwprep: cannot list the packages' IOKit services: %v\n", err)
		if !*packages {
			packagesErr = errors.Join(packagesErr, fmt.Errorf("the packages' IOKit services are still listed: %w", err))
		}
	}
	// Use a single set for both the launchd cache and disabled.plist. This
	// boot option is independent of packages and never edits the saved .orig.
	display := *carPlay && carPlayPhone(*root)
	if display {
		restored["com.apple.carkitd"] = true
		restored["com.apple.caraccessoryd"] = true
	}
	if len(restored) == 0 {
		if err := syncRestoredJobs(*root, nil); err != nil {
			packagesErr = errors.Join(packagesErr, fmt.Errorf("optional firmware jobs are still registered: %w", err))
		}
	}
	stageErr := stageSystemApps(*root)
	jobErr := disableDaemonsBut(filepath.Join(*root, "private/var/db/com.apple.xpc.launchd"), isWatch(*root), restored)
	if jobErr == nil {
		jobErr = pruneLaunchdCache(*root)
	}
	if errors.Is(stageErr, errLaunchIndex) {
		indexErr := stageErr
		defer func() { result = errors.Join(indexErr, result) }()
		stageErr = nil // Keep current independent package and daemon maintenance.
	}
	if stageErr != nil || jobErr != nil || packagesErr != nil {
		return errors.Join(packagesErr, stageErr, jobErr)
	}
	if err := refreshCachePatches(*root); err != nil {
		return errors.Join(err, ensureOwnJobs(*root))
	}
	if err := refreshSoftPacga(*root, pacgaByCore); err != nil {
		return errors.Join(err, ensureOwnJobs(*root))
	}
	if !isWatch(*root) {
		if err := ensureStorePaths(*root); err != nil {
			return err
		}
		// Wi-Fi registration can retry next boot. A damaged preferences
		// file must not prevent DNS registration or the CPU overlay refresh.
		if err := syncWifiService(*root, true); err != nil {
			fmt.Fprintf(os.Stderr, "fwprep: cannot refresh Wi-Fi service: %v\n", err)
		}
		if err := seedAirPlayClock(*root); err != nil {
			fmt.Fprintf(os.Stderr, "fwprep: cannot set AirPlay's network clock: %v\n", err)
		}
		seedScreenRecording(*root)
		if err := seedManagedGlobalPrefs(*root, false); err != nil {
			fmt.Fprintf(os.Stderr, "fwprep: cannot set managed global preferences: %v\n", err)
		}
	}
	if err := ensureOwnJobs(*root); err != nil {
		return err
	}
	// Once the cache is whole and made of the firmware's again, where it had to be: the jobs
	// requested by CarPlay or packages' IOKit services.
	if len(restored) > 0 {
		if err := syncRestoredJobs(*root, restored); err != nil {
			if display {
				return fmt.Errorf("restore optional firmware jobs: %w", err)
			}
			fmt.Fprintf(os.Stderr, "fwprep: cannot bring back the jobs of the packages' IOKit services: %v\n", err)
		}
	}
	// After the cache is whole: a package's job must not keep the system's from being made.
	// (Taking them out was done first, and again here costs a look at the cache.)
	if err := syncPackageJobs(*root, *packages && !isWatch(*root)); err != nil {
		if !*packages {
			return fmt.Errorf("the packages' launch daemons are still registered: %w", err)
		}
		fmt.Fprintf(os.Stderr, "fwprep: cannot register the packages' launch daemons: %v\n", err)
	}
	if err := saveCPUOverlay(filepath.Join(*root, "private/preboot/Cryptexes/OS", iosCacheDir)); err != nil {
		return err
	}
	// The app runs this before every boot.
	clearSetAside(*root)
	// Last: a failure here must not hold the other jobs back.
	return quarantineBrokenPosters(*root)
}
