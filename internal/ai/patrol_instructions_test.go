package ai

import (
	"strings"
	"testing"
)

func describePatrolParts(parts []PatrolInstructionPart) string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part.Kind == PatrolInstructionWatch {
			out = append(out, part.Watch.Brief())
			continue
		}
		kind := string(part.Kind)
		if part.Forbids {
			kind = "forbidden"
		}
		out = append(out, kind+": "+part.Text)
	}
	return strings.Join(out, " | ")
}

func TestReadPatrolInstruction(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"Tell me if it stops", "Tell me if it stops"},
		{"let me know when pihole goes down", "Tell me if it stops"},
		{"Alert me if the container isn't running", "Tell me if it stops"},
		{"make sure pihole stays online", "Tell me if it stops"},
		{"Tell me if this stops or the disk is filling up", "Tell me if it stops | Tell me 7 days before the disk fills up"},
		{"warn me two weeks before the drive fills up", "Tell me 14 days before the disk fills up"},
		{"if a drive looked like it's going to fill up soon", "Tell me 7 days before the disk fills up"},
		{"Tell me when we run out of space", "Tell me 7 days before the disk fills up"},
		{"tell me if disk goes over 85%", "Tell me if the disk goes over 85%"},
		{"tell me when there is less than 10% disk space left", "Tell me if the disk goes over 90%"},
		{"Tell me if CPU or memory goes over 80% for 10 minutes", "Tell me if CPU stays over 80% for 10 minutes | Tell me if memory stays over 80% for 10 minutes"},
		{"alert me about high cpu", "Tell me if CPU stays over 90% for 5 minutes"},
		{"tell me if it's running out of memory", "Tell me if memory stays over 90% for 5 minutes"},
		{"Tell me if the temperature goes above 75 degrees", "Tell me if the temperature goes over 75°C"},
		{"tell me if the temperature goes over 176F", "Tell me if the temperature goes over 80°C"},
		{"Please let me know if it stops, and if the disk is nearly full. Tell me if it stops.", "Tell me if it stops | Tell me 7 days before the disk fills up"},

		{"tell me if my films stop downloading", "Tell me if downloads stop for 6 hours"},
		{"alert me if in Radarr my films stop downloading", "Tell me if downloads stop for 6 hours"},
		{"let me know if films or episodes aren't downloading for 2 hours", "Tell me if downloads stop for 2 hours"},
		{"tell me if nothing downloads for a day", "Tell me if downloads stop for 24 hours"},
		{"tell me if the torrents stop seeding", "Tell me if torrents stop seeding"},
		{"Tell me if DNS stops answering or ad blocking gets switched off", "Tell me if ad blocking stops working"},
		{"tell me if DNS or ad blocking stops", "Tell me if ad blocking stops working"},
		{"tell me if pihole stops blocking ads", "Tell me if ad blocking stops working"},
		{"tell me if it stops or if my torrents stop seeding", "Tell me if it stops | Tell me if torrents stop seeding"},

		// Never quietly replaced by the nearest thing Patrol can watch.
		{"tell me if radarr stops", "unclear: tell me if radarr stops"},
		{"tell me when a film finishes downloading", "unclear: tell me when a film finishes downloading"},
		{"tell me if films stop downloading for 5 weeks", "unclear: tell me if films stop downloading for 5 weeks"},
		{"tell me if downloads are slow", "unclear: tell me if downloads are slow"},
		{"tell me if a torrent is seeding", "unclear: tell me if a torrent is seeding"},
		{"tell me about dns", "unclear: tell me about dns"},
		{"tell me if it stops responding", "unclear: tell me if it stops responding"},
		{"tell me if the disk is failing", "unclear: tell me if the disk is failing"},
		{"tell me if cpu drops below 5%", "unclear: tell me if cpu drops below 5%"},
		{"tell me if memory stays over 90% for 5 hours", "unclear: tell me if memory stays over 90% for 5 hours"},
		{"tell me if the disk goes over 100%", "unclear: tell me if the disk goes over 100%"},
		{"Don't tell me if it stops", "unclear: Don't tell me if it stops"},
		{"ignore high CPU", "unclear: ignore high CPU"},
		{"tell me if it is running", "unclear: tell me if it is running"},

		{"Keep Pi-hole and its packages up to date", "do: Keep Pi-hole and its packages up to date"},
		{"Tell me if it stops. Update packages every Sunday.", "Tell me if it stops | do: Update packages every Sunday"},
		{"Tell me if it stops and restart it", "Tell me if it stops | do: restart it"},
		{"tell me when updates are available", "unclear: tell me when updates are available"},
		{"  ", ""},

		// A limit, time or place Patrol would otherwise drop without a word.
		{"Tell me if CPU goes over 80% at night", "unclear: Tell me if CPU goes over 80% at night"},
		{"Tell me if CPU stays over 80% for two hours", "unclear: Tell me if CPU stays over 80% for two hours"},
		{"Tell me if CPU stays over 80% for ten minutes", "Tell me if CPU stays over 80% for 10 minutes"},
		{"Tell me if CPU stays over 80% for 15mins", "Tell me if CPU stays over 80% for 15 minutes"},
		{"Tell me if CPU is over 90% longer than 30 minutes", "Tell me if CPU stays over 90% for 30 minutes"},
		{"Tell me if CPU is high for a while", "Tell me if CPU stays over 90% for 5 minutes"},
		{"Tell me if the disk is over 90% for 2 hours", "unclear: Tell me if the disk is over 90% for 2 hours"},
		{"Tell me if memory goes over 8GB", "unclear: Tell me if memory goes over 8GB"},
		{"Tell me if swap memory goes over 50%", "unclear: Tell me if swap memory goes over 50%"},
		{"Tell me if disk use grows by 10% in a day", "unclear: Tell me if disk use grows by 10% in a day"},
		{"Tell me when 20% of the disk is free", "Tell me if the disk goes over 80%"},
		{"Tell me five days before the disk fills up", "Tell me 5 days before the disk fills up"},
		{"Tell me 12 hours before the disk is full", "unclear: Tell me 12 hours before the disk is full"},
		{"Tell me if the 500GB drive fills up", "Tell me 7 days before the disk fills up"},
		{"Tell me if vm101 temperature goes over 60", "Tell me if the temperature goes over 60°C"},
		{"Tell me if the temperature on node 120 goes over 60", "Tell me if the temperature goes over 60°C"},
		{"70 degrees is too hot", "Tell me if the temperature goes over 70°C"},
		{"Tell me if the CPU temp goes over 80", "Tell me if the temperature goes over 80°C"},
		{"Tell me if the GPU temp goes over 80", "unclear: Tell me if the GPU temp goes over 80"},
		{"Shut it down if the temperature goes over 90C", "do: Shut it down if the temperature goes over 90C"},
		{"warn if the last backup is older than 2 days", "unclear: warn if the last backup is older than 2 days"},

		// Asking for quiet is not asking to be told.
		{"No need to tell me if it stops", "unclear: No need to tell me if it stops"},
		{"I'm not interested in CPU over 90%", "unclear: I'm not interested in CPU over 90%"},
		{"Mute high cpu alerts", "unclear: Mute high cpu alerts"},
		{"Turn off alerts for high memory", "unclear: Turn off alerts for high memory"},
		{"Stop alerts about high memory", "unclear: Stop alerts about high memory"},
		{"High memory is normal here", "unclear: High memory is normal here"},
		{"It's okay if it stops", "unclear: It's okay if it stops"},
		{"No me avises si la CPU supera el 80%", "unclear: No me avises si la CPU supera el 80%"},
		{"Bitte CPU über 90% ignorieren", "unclear: Bitte CPU über 90% ignorieren"},

		{"Don't restart it", "forbidden: Don't restart it"},
		{"never touch this VM", "forbidden: never touch this VM"},
		{"You shouldn't update this", "forbidden: You shouldn't update this"},
		{"This must not be restarted", "forbidden: This must not be restarted"},
		{"No restarts please", "forbidden: No restarts please"},
		{"leave this alone", "forbidden: leave this alone"},
		{"Ask me before restarting it", "forbidden: Ask me before restarting it"},
		{"Don't restart it when someone is watching", "forbidden: Don't restart it when someone is watching"},
		{"Tell me if it stops, but don't restart it", "Tell me if it stops | forbidden: don't restart it"},
		{"Do not change anything here and tell me if it stops", "forbidden: Do not change anything here | Tell me if it stops"},
		{"Tell me if DNS is slow. Never reboot it.", "unclear: Tell me if DNS is slow | forbidden: Never reboot it"},
		{"tell me if it can't start", "unclear: tell me if it can't start"},
		{"don't tell me if it restarts", "unclear: don't tell me if it restarts"},
	} {
		if got := describePatrolParts(ReadPatrolInstruction(tc.text, "pihole")); got != tc.want {
			t.Errorf("%q\n got %q\nwant %q", tc.text, got, tc.want)
		}
	}
}

func TestPatrolWatchBriefReadsBackAsTheSameWatch(t *testing.T) {
	specs := []PatrolWatchSpec{
		{Kind: PatrolWatchRunning}, {Kind: PatrolWatchSeeding}, {Kind: PatrolWatchBlocking},
		{Kind: PatrolWatchDownloads, Hours: 1}, {Kind: PatrolWatchDownloads, Hours: 6}, {Kind: PatrolWatchDownloads, Hours: 72},
	}
	for _, days := range []int{1, 2, 7, 14, 30} {
		specs = append(specs, PatrolWatchSpec{Kind: PatrolWatchDiskFilling, Days: days})
	}
	for _, limit := range []float64{1, 50, 87.5, 99} {
		specs = append(specs, PatrolWatchSpec{Kind: PatrolWatchDisk, Threshold: limit})
		for _, minutes := range []int{1, 5, 60} {
			specs = append(specs,
				PatrolWatchSpec{Kind: PatrolWatchCPU, Threshold: limit, Minutes: minutes},
				PatrolWatchSpec{Kind: PatrolWatchMemory, Threshold: limit, Minutes: minutes})
		}
	}
	for _, limit := range []float64{20, 80, 150} {
		specs = append(specs, PatrolWatchSpec{Kind: PatrolWatchTemperature, Threshold: limit})
	}
	// Names that look like instruction words must not change the reading.
	for _, name := range []string{"", "pihole", "web and db", "cpu", "disk (old)"} {
		for _, spec := range specs {
			got, ok := patrolWatchForBrief(spec.Brief(), name)
			if !ok || got != spec {
				t.Errorf("name %q, brief %q read back as %+v, %v; want %+v", name, spec.Brief(), got, ok, spec)
			}
		}
	}
}

func TestPatrolWatchForEverythingNeverWidensTheRequest(t *testing.T) {
	for brief, want := range map[string]string{
		"Tell me if anything stops running":        "Tell me if it stops",
		"Let me know when something goes down":     "Tell me if it stops",
		"Tell me if any of them goes offline":      "Tell me if it stops",
		"Alert me about high CPU":                  "Tell me if CPU stays over 90% for 5 minutes",
		"Warn me two weeks before a disk fills up": "Tell me 14 days before the disk fills up",
		"Tell me if downloads stop":                "Tell me if downloads stop for 6 hours",
		// Each names something that a watch on everything would drop.
		"Tell me if the backup disk goes over 80%": "",
		"Tell me if the disk on nas fills up":      "",
		"Tell me if jellyfin stops":                "",
	} {
		spec, ok := patrolWatchForEverything(brief)
		if got := map[bool]string{true: spec.Brief()}[ok]; got != want {
			t.Errorf("%q = %q, want %q", brief, got, want)
		}
	}
}
