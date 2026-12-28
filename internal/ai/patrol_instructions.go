package ai

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// PatrolInstructionKind says what Patrol made of one part of an instruction.
type PatrolInstructionKind string

const (
	// PatrolInstructionWatch is a part Patrol can watch by itself, without AI.
	PatrolInstructionWatch PatrolInstructionKind = "watch"
	// PatrolInstructionDo asks Patrol to change something.
	PatrolInstructionDo PatrolInstructionKind = "do"
	// PatrolInstructionUnclear is a part the built-in reader does not
	// understand. It may still be saved for a configured AI model to work out.
	PatrolInstructionUnclear PatrolInstructionKind = "unclear"
)

// PatrolWatchKind names a check Patrol runs from collected data alone.
type PatrolWatchKind string

const (
	PatrolWatchRunning     PatrolWatchKind = "running"
	PatrolWatchDiskFilling PatrolWatchKind = "disk_filling"
	PatrolWatchDisk        PatrolWatchKind = "disk_above"
	PatrolWatchCPU         PatrolWatchKind = "cpu_above"
	PatrolWatchMemory      PatrolWatchKind = "memory_above"
	PatrolWatchTemperature PatrolWatchKind = "temperature_above"
	// These ask a connected app, see patrol_apps.go.
	PatrolWatchDownloads PatrolWatchKind = "downloads_stopped"
	PatrolWatchSeeding   PatrolWatchKind = "seeding_stopped"
	PatrolWatchBlocking  PatrolWatchKind = "blocking_stopped"
)

const (
	patrolWatchDefaultFillDays    = 7
	patrolWatchMaxFillDays        = 30
	patrolWatchDefaultUsage       = 90.0
	patrolWatchDefaultTemperature = 80.0
	patrolWatchDefaultMinutes     = 5
	patrolWatchMaxMinutes         = 60
	patrolWatchDefaultStuckHours  = 6
	patrolWatchMaxStuckHours      = 72
)

// PatrolWatchSpec is one check with its limits filled in.
type PatrolWatchSpec struct {
	Kind PatrolWatchKind `json:"kind"`
	// Threshold is a percentage, or degrees Celsius for a temperature.
	Threshold float64 `json:"threshold,omitempty"`
	// Days is how long before a disk fills Patrol should say so.
	Days int `json:"days,omitempty"`
	// Minutes is how long a reading must stay over Threshold.
	Minutes int `json:"minutes,omitempty"`
	// Hours is how long downloads may make no progress.
	Hours int `json:"hours,omitempty"`
}

// PatrolInstructionPart is one part of an instruction as Patrol understood it.
type PatrolInstructionPart struct {
	Kind  PatrolInstructionKind
	Text  string
	Watch *PatrolWatchSpec
	// Forbids is true for a part that tells Pulse to leave something alone. An
	// instruction can't enforce that, so it must never look as if it does.
	Forbids bool
}

// Brief states a watch in the words Patrol saves. Reading a brief back always
// gives the same watch, so the saved sentence is the whole definition.
func (s PatrolWatchSpec) Brief() string {
	switch s.Kind {
	case PatrolWatchRunning:
		return "Tell me if it stops"
	case PatrolWatchDiskFilling:
		if s.Days == 1 {
			return "Tell me 1 day before the disk fills up"
		}
		return fmt.Sprintf("Tell me %d days before the disk fills up", s.Days)
	case PatrolWatchDisk:
		return fmt.Sprintf("Tell me if the disk goes over %s%%", formatPatrolWatchNumber(s.Threshold))
	case PatrolWatchCPU:
		return fmt.Sprintf("Tell me if CPU stays over %s%% for %s", formatPatrolWatchNumber(s.Threshold), formatPatrolWatchMinutes(s.Minutes))
	case PatrolWatchMemory:
		return fmt.Sprintf("Tell me if memory stays over %s%% for %s", formatPatrolWatchNumber(s.Threshold), formatPatrolWatchMinutes(s.Minutes))
	case PatrolWatchTemperature:
		return fmt.Sprintf("Tell me if the temperature goes over %s°C", formatPatrolWatchNumber(s.Threshold))
	case PatrolWatchDownloads:
		return "Tell me if downloads stop for " + formatPatrolWatchHours(s.Hours)
	case PatrolWatchSeeding:
		return "Tell me if torrents stop seeding"
	case PatrolWatchBlocking:
		return "Tell me if ad blocking stops working"
	default:
		return ""
	}
}

func formatPatrolWatchHours(hours int) string {
	if hours == 1 {
		return "1 hour"
	}
	return fmt.Sprintf("%d hours", hours)
}

func formatPatrolWatchNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func formatPatrolWatchMinutes(minutes int) string {
	if minutes == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", minutes)
}

const patrolCountWords = `one|two|three|four|five|six|seven|eight|nine|ten|fifteen|twenty|thirty|(?:a )?couple(?: of)?`

var patrolCounts = map[string]int{
	"a": 1, "an": 1, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8,
	"nine": 9, "ten": 10, "fifteen": 15, "twenty": 20, "thirty": 30,
}

// patrolReadCount reads "10", "ten" and "a couple of".
func patrolReadCount(word string) (float64, bool) {
	word = strings.ToLower(word)
	if strings.Contains(word, "couple") {
		return 2, true
	}
	if count, ok := patrolCounts[word]; ok {
		return float64(count), true
	}
	value, err := strconv.ParseFloat(word, 64)
	return value, err == nil
}

var (
	patrolSentenceBreak = regexp.MustCompile(`[!?;\n]+|\.(?:\s+|$)`)
	patrolClauseBreak   = regexp.MustCompile(`(?i)\s*,\s*(?:and|or|then)?\s+|\s+(?:and|or|then)\s+`)

	patrolAskOnly   = regexp.MustCompile(`(?i)^(?:please\s+)?(?:tell|let|alert|warn|notify|ping|message|email)(?:\s+me)?(?:\s+know)?(?:\s+(?:if|when|before))?$`)
	patrolAskPrefix = regexp.MustCompile(`(?i)\b(?:tell|let|alert|warn|notify|ping|message|email)\s+me\b|^\s*(?:please\s+)?(?:alert|warn|notify)\b|\bwant to know\b|\bwatch\b|\bmonitor\b|\blook out\b|\bkeep an eye\b`)
	// A sentence that rules something out must never be read as asking for it.
	patrolNegation = regexp.MustCompile(`(?i)\b(?:don['’]?t|do not|never|ignor\w*|except|unless|without|stop (?:telling|alerting|warning|watching|notifying)|` +
		`(?:should|must|may)(?:\s+not|n['’]?t)|can(?:not|['’]?t)|avoid|no need|not interested|mute|silence|skip|(?:stop|turn off|disable) (?:\w+ ){0,3}(?:alerts?|warnings?|notifications?)|` +
		`(?:is|are|it['’]?s|that['’]?s)\s+(?:\w+ly\s+)?(?:fine|ok(?:ay)?|normal|expected|intentional|allowed)|` +
		// Numbers and "CPU" read the same in other languages, "not" doesn't.
		`nicht|kein\w*|niet|geen|ne|pas|no me|não)\b|^\s*(?:please\s+)?no\b`)
	patrolChangeWords  = regexp.MustCompile(`(?i)\b(?:(?:re)?start\w*|reboot\w*|(?:touch|chang|mov|migrat|updat|upgrad|delet|remov|prun|resiz|kill|install|stopp)(?:e|es|ed|ing)?|stop it|shut\s+(?:it\s+)?down|power\s+(?:it\s+)?off|fix(?:es|ing)?|repair|patch)\b`)
	patrolHandsOff     = regexp.MustCompile(`(?i)\b(?:hands off|off[ -]limits|leave (?:\S+ ){1,4}alone)\b|\bask (?:me )?(?:first |before )`)
	patrolSoftNegation = regexp.MustCompile(`(?i)^(?:except|unless|without)$`)
	patrolAsking       = regexp.MustCompile(`(?i)\b(?:tell|let|alert|warn|notify|ping|message|email)\b`)
	patrolCondition    = regexp.MustCompile(`(?i)\b(?:if|when|whenever)\b`)
	patrolForbidBreak  = regexp.MustCompile(`(?i)\s*,\s*(?:and|but)?\s+|\s+(?:and|but)\s+`)

	patrolDoWords = regexp.MustCompile(`(?i)\b(?:updat(?:e|es|ed|ing)|upgrad(?:e|es|ed|ing)|up[ -]to[ -]date|patch(?:es|ing)?|install|restart|reboot|fix|repair|clean(?: ?up)?|prune|delete|remove|back ?up|start it)\b`)

	patrolPercent     = regexp.MustCompile(`(\d{1,3}(?:\.\d+)?)\s*(?:%|per ?cent\b)`)
	patrolFreePercent = regexp.MustCompile(`(?i)\d\s*(?:%|per ?cent)\s*(?:of\s+)?(?:\w+\s+){0,4}(?:free|left|remaining|spare)\b|\bfree\b[^.]*\b(?:below|under|less than)\b`)
	patrolBelow       = regexp.MustCompile(`(?i)\b(?:below|under|less than|drops?|falls?|lower than|fewer than)\b`)
	patrolDays        = regexp.MustCompile(`(?i)\b(\d{1,3}|an?|` + patrolCountWords + `)\s+(day|week|month)s?\b`)
	patrolDuration    = regexp.MustCompile(`(?i)\b(?:for\s+(?:more than\s+|over\s+|longer than\s+|at least\s+)?|longer than\s+)(\d{1,3}(?:\.\d+)?|an?|half an|` + patrolCountWords + `)\s*(seconds?|minutes?|mins?|m|hours?|hrs?|h)\b`)
	patrolTimeUnit    = regexp.MustCompile(`(?i)(?:\b|\d)(?:seconds?|secs?|minutes?|mins?|hours?|hrs?|days?|weeks?|months?)\b|\d(?:s|m|h|d)\b`)
	patrolVagueTime   = regexp.MustCompile(`(?i)\bfor\s+(?:a (?:few|bit|while|long time)|some|several|too long)(?:\s+(?:minutes?|mins?|time))?\b`)
	patrolDegrees     = regexp.MustCompile(`(?i)\b(\d{2,3}(?:\.\d+)?)\s*(?:°\s*([cf])?|degrees?\s*(c|f|celsius|fahrenheit)?\b|(c|f)\b)?`)

	patrolDiskNoun = regexp.MustCompile(`(?i)\b(?:disks?|drives?|storage|file ?systems?|volumes?|disk space|space)\b`)
	patrolDiskFull = regexp.MustCompile(`(?i)\b(?:fill(?:s|ing|ed)?|full|run(?:s|ning)?\s+(?:out|low)|out of|low on|low)\b`)
	patrolCPUNoun  = regexp.MustCompile(`(?i)\b(?:cpu|processor)\b`)
	patrolMemNoun  = regexp.MustCompile(`(?i)\b(?:memory|ram)\b`)
	patrolTempNoun = regexp.MustCompile(`(?i)\b(?:temperatures?|temps?|overheat(?:s|ing)?|(?:too|gets?|runs?|running)\s+hot)\b`)
	// A time of day, a change or an amount says when to tell someone, and Patrol
	// has no check for it.
	patrolQualifier = regexp.MustCompile(`(?i)\b(?:nights?|overnight|daytime|during|between|while|weekends?|weekdays?|every (?:hour|day|week)|all (?:day|night)|average|than (?:normal|usual)|swap|gpu)\b|` +
		`\b(?:grow|jump|rise|increase|climb|go up|goes up)s?\s+(?:by\s+)?(?:more than\s+)?\d+\s*(?:%|per ?cent)`)
	patrolSizeLimit = regexp.MustCompile(`(?i)\b(?:over|above|below|under|than|hits?|reach(?:es)?|only|past|exceeds?|with|using|uses)\s+\d+(?:\.\d+)?\s*(?:[kmgt]i?b|gigs?|gigabytes?|megabytes?|terabytes?)\b|` +
		`\d\s*(?:[kmgt]i?b|gigs?|gigabytes?|megabytes?|terabytes?)\s+(?:of\s+)?(?:\w+\s+){0,2}(?:free|left|remaining|used|memory|ram)\b`)
	// "shut it down if it gets too hot" asks for more than being told.
	patrolActStart  = regexp.MustCompile(`(?i)^(?:please\s+|then\s+|automatically\s+)*(?:shut|kill|stop|power|move|migrate|resize|increase|expand|extend|grow|limit|throttle|free up|set)\b`)
	patrolCPUTemp   = regexp.MustCompile(`(?i)\b(?:cpu|processor|core)\s+(temp(?:erature)?s?)\b`)
	patrolHighWords = regexp.MustCompile(`(?i)\b(?:high|over|above|exceeds?|more than|past|reach(?:es)?|hits?|maxe[sd]|maxed|spikes?|run(?:s|ning)?\s+(?:out|low)|low on|out of|full|overheat(?:s|ing)?|hot)\b`)

	patrolDownVerbs = `(?:suddenly\s+|ever\s+|unexpectedly\s+)*(?:stops?|stopped|crash(?:es|ed)?|dies|died|goes?\s+(?:down|offline)|(?:is|are|isn['’]?t|is not)\s+(?:down|offline|stopped|running)|shuts?\s+down|not\s+running)(?:\s+(?:running|working|unexpectedly|for any reason))?`
	patrolUpWords   = regexp.MustCompile(`(?i)^(?:please\s+)?(?:make sure|ensure|check|watch)\s+(?:that\s+)?(.+?)\s+(?:is|stays?|keeps?|remains?)\s+(?:up|online|running)$`)
)

// What someone means by an app doing its job, in the words people use for it.
var (
	patrolStopWords = `(?:stops?|stopped|stopping|stalls?|stalled|(?:gets?|is|are)\s+stuck|(?:is|are|has|have)(?:\s+not|n['’]?t)|fails?|failed|failing|goes?\s+(?:off|down)|(?:is|are|gets?)\s+(?:turned\s+|switched\s+)?(?:off|disabled|down))`
	patrolMedia     = `(?:films?|movies?|tv|shows?|series|episodes?|downloads?|radarr|sonarr|it|they)`

	patrolDownloadsStop = regexp.MustCompile(`(?i)^(?:.*\b(?:if|when|whenever)\s+)?(?:(?:in|on)\s+(?:radarr|sonarr)\s+)?(?:my\s+|the\s+|any\s+)?(?:` +
		patrolMedia + `(?:\s+(?:films?|movies?|shows?|episodes?|series))?\s+` + patrolStopWords + `\s+(?:being\s+)?download(?:ing|ed)?|` +
		`downloads?\s+` + patrolStopWords + `|` +
		`nothing\s+(?:is\s+|has\s+|gets?\s+)?(?:been\s+)?download(?:s|ed|ing)?)` +
		`(?:\s+for\s+.+)?$`)
	patrolSeedingStop = regexp.MustCompile(`(?i)^(?:.*\b(?:if|when|whenever)\s+)?(?:in\s+(?:qbittorrent|torrents)\s+)?(?:my\s+|the\s+|any\s+)?(?:` +
		`(?:torrents?|qbittorrent|it|they)\s+` + patrolStopWords + `\s+seeding|seeding\s+` + patrolStopWords + `|nothing\s+is\s+seeding)$`)
	patrolBlockingStop = regexp.MustCompile(`(?i)^(?:.*\b(?:if|when|whenever)\s+)?(?:my\s+|the\s+)?(?:` +
		`(?:ad[ -]?)?blocking|dns(?:\s+blocking)?|(?:pi-?hole|it)\s+` + patrolStopWords + `\s+(?:blocking|answering|resolving)(?:\s+(?:ads|dns))?)` +
		`(?:\s+` + patrolStopWords + `)?(?:\s+(?:working|answering|resolving))?$`)
	patrolStopAnywhere = regexp.MustCompile(`(?i)\b` + patrolStopWords)
	// "films or episodes stop downloading" is one request with two names.
	patrolSharedSubject = regexp.MustCompile(`(?i)\b(films?|movies?|shows?|episodes?|series|dns|(?:ad[ -]?)?blocking)\s+(?:or|and)\s+(films?|movies?|shows?|episodes?|series|dns|(?:ad[ -]?)?blocking)\b`)
	patrolSharedNames   = regexp.MustCompile(`(?i)\b(films?|movies?|shows?|episodes?|series|dns|(?:ad[ -]?)?blocking)/(films?|movies?|shows?|episodes?|series|dns|(?:ad[ -]?)?blocking)\b`)
	patrolStuckHours    = regexp.MustCompile(`(?i)\bfor\s+(?:more than\s+|over\s+|longer than\s+|at least\s+)?(\d{1,3}|an?|one)\s+(hour|day)s?$`)
)

// patrolAppWatch reads a clause about what a connected app does.
func patrolAppWatch(clause string) (PatrolWatchSpec, bool) {
	switch {
	case patrolDownloadsStop.MatchString(clause):
		hours, ok := patrolStuckHoursOf(clause)
		return PatrolWatchSpec{Kind: PatrolWatchDownloads, Hours: hours}, ok
	case patrolSeedingStop.MatchString(clause):
		return PatrolWatchSpec{Kind: PatrolWatchSeeding}, true
	case patrolBlockingStop.MatchString(clause) && patrolStopAnywhere.MatchString(clause):
		return PatrolWatchSpec{Kind: PatrolWatchBlocking}, true
	default:
		return PatrolWatchSpec{}, false
	}
}

func patrolStuckHoursOf(clause string) (int, bool) {
	if !regexp.MustCompile(`(?i)\sfor\s`).MatchString(clause) {
		return patrolWatchDefaultStuckHours, true
	}
	match := patrolStuckHours.FindStringSubmatch(clause)
	if match == nil {
		return 0, false
	}
	amount, err := strconv.Atoi(match[1])
	if err != nil {
		amount = 1
	}
	if strings.EqualFold(match[2], "day") {
		amount *= 24
	}
	return amount, amount >= 1 && amount <= patrolWatchMaxStuckHours
}

const patrolGenericSubject = `(?:it|this|that|(?:the|this|my)\s+(?:container|lxc|vm|virtual machine|guest|machine|server|box|host|node))`

// ReadPatrolInstruction works out, without AI, what each part of an instruction
// asks for. resourceName is the thing the instruction is about.
//
// It only claims a part it can watch exactly. "Tell me if DNS stops answering"
// is not "tell me if the container stops", and reading it that way would leave
// someone believing they are covered, so anything else is reported as unclear.
func ReadPatrolInstruction(text, resourceName string) []PatrolInstructionPart {
	parts := make([]PatrolInstructionPart, 0, 4)
	for _, sentence := range patrolSentenceBreak.Split(text, -1) {
		sentence = strings.Join(strings.Fields(sentence), " ")
		sentence = strings.Trim(sentence, " ,.")
		if sentence == "" {
			continue
		}
		sentence = patrolCPUTemp.ReplaceAllString(sentence, "$1")
		sentence = patrolSharedSubject.ReplaceAllString(sentence, "$1/$2")
		parts = append(parts, readPatrolSentence(sentence, resourceName)...)
	}
	return mergePatrolInstructionParts(parts)
}

func readPatrolSentence(sentence, resourceName string) []PatrolInstructionPart {
	if asked, forbidden, forbiddenFirst := splitPatrolForbidden(sentence); forbidden != "" {
		parts := []PatrolInstructionPart{{Kind: PatrolInstructionUnclear, Text: forbidden, Forbids: true}}
		if asked == "" {
			return parts
		}
		if forbiddenFirst {
			return append(parts, readPatrolSentence(asked, resourceName)...)
		}
		return append(readPatrolSentence(asked, resourceName), parts...)
	}
	if patrolNegation.MatchString(sentence) {
		return []PatrolInstructionPart{{Kind: PatrolInstructionUnclear, Text: sentence}}
	}
	if whole := readPatrolClause(sentence, sentence, resourceName); whole.Kind == PatrolInstructionWatch && countPatrolTopics(sentence) <= 1 {
		if !patrolClauseBreak.MatchString(sentence) {
			return []PatrolInstructionPart{whole}
		}
	}

	asks := patrolAskPrefix.MatchString(sentence)
	clauses := patrolClauseBreak.Split(sentence, -1)
	parts := make([]PatrolInstructionPart, 0, len(clauses))
	for i := 0; i < len(clauses); i++ {
		clause := strings.Trim(clauses[i], " ,.")
		if clause == "" || patrolAskOnly.MatchString(clause) {
			continue
		}
		condition := clause
		// "if CPU or memory goes over 80%": the limit belongs to both.
		if countPatrolTopics(clause) == 1 && !patrolHighWords.MatchString(clause) && !patrolPercent.MatchString(clause) && !patrolDiskFull.MatchString(clause) {
			for _, later := range clauses[i+1:] {
				if countPatrolTopics(later) > 0 && patrolPercent.MatchString(later) {
					condition = clause + " " + patrolConditionOf(later)
					break
				}
			}
		}
		part := readPatrolClause(clause, condition, resourceName)
		if part.Kind == PatrolInstructionDo && asks && !patrolStartsWithDo(clause) {
			part.Kind = PatrolInstructionUnclear
		}
		// "keep Pi-hole and its packages up to date" is one request.
		if part.Kind == PatrolInstructionDo && len(parts) > 0 && parts[len(parts)-1].Kind == PatrolInstructionUnclear &&
			strings.HasPrefix(strings.ToLower(parts[len(parts)-1].Text), "keep") {
			parts[len(parts)-1] = PatrolInstructionPart{Kind: PatrolInstructionDo, Text: parts[len(parts)-1].Text + " and " + clause}
			continue
		}
		parts = append(parts, part)
	}
	return parts
}

// patrolForbidsChange is true for "don't restart it", but not for "tell me if
// it doesn't start", which asks about something.
func patrolForbidsChange(text string) bool {
	if patrolAsking.MatchString(text) {
		return false
	}
	if patrolHandsOff.MatchString(text) {
		return true
	}
	at := patrolNegation.FindStringIndex(text)
	return at != nil && !patrolCondition.MatchString(text[:at[0]]) && !patrolSoftNegation.MatchString(text[at[0]:at[1]]) && patrolChangeWords.MatchString(text[at[0]:])
}

// splitPatrolForbidden takes "don't restart it" out of a sentence. What is left
// is a request of its own: "tell me if it stops, but don't restart it".
func splitPatrolForbidden(sentence string) (asked, forbidden string, forbiddenFirst bool) {
	if patrolForbidsChange(sentence) {
		return "", sentence, false
	}
	for _, at := range patrolForbidBreak.FindAllStringIndex(sentence, -1) {
		head, tail := sentence[:at[0]], sentence[at[1]:]
		if patrolForbidsChange(tail) && !patrolNegation.MatchString(head) {
			return head, tail, false
		}
		if patrolForbidsChange(head) && !patrolNegation.MatchString(tail) {
			return tail, head, true
		}
	}
	return "", "", false
}

var patrolDoStart = regexp.MustCompile(`(?i)^(?:please\s+|then\s+|automatically\s+)*(?:keep|updat|upgrad|patch|install|restart|reboot|fix|repair|clean|prune|delete|remove|back|start)`)

func patrolStartsWithDo(clause string) bool {
	return patrolDoStart.MatchString(clause) || patrolActStart.MatchString(clause)
}

func patrolConditionOf(clause string) string {
	if at := patrolHighWords.FindStringIndex(clause); at != nil {
		return clause[at[0]:]
	}
	return clause
}

func countPatrolTopics(clause string) int {
	count := 0
	for _, noun := range []*regexp.Regexp{patrolDiskNoun, patrolCPUNoun, patrolMemNoun, patrolTempNoun} {
		if noun.MatchString(clause) {
			count++
		}
	}
	return count
}

// readPatrolClause reads one clause. condition is the clause together with a
// limit it shares with a later one.
func readPatrolClause(clause, condition, resourceName string) PatrolInstructionPart {
	unclear := PatrolInstructionPart{Kind: PatrolInstructionUnclear, Text: clause}
	watch := func(spec PatrolWatchSpec) PatrolInstructionPart {
		return PatrolInstructionPart{Kind: PatrolInstructionWatch, Text: clause, Watch: &spec}
	}
	if patrolDoWords.MatchString(clause) || patrolActStart.MatchString(clause) {
		return PatrolInstructionPart{Kind: PatrolInstructionDo, Text: clause}
	}
	if countPatrolTopics(clause) > 1 {
		return unclear
	}
	if spec, ok := patrolAppWatch(patrolSharedNames.ReplaceAllString(clause, "$2")); ok {
		return watch(spec)
	}

	if countPatrolTopics(clause) == 1 && (patrolQualifier.MatchString(patrolVagueTime.ReplaceAllString(condition, "")) || patrolSizeLimit.MatchString(condition)) {
		return unclear
	}

	percent, hasPercent := patrolLimitPercent(condition)
	if hasPercent && percent < 1 {
		return unclear
	}
	switch {
	case patrolDiskNoun.MatchString(clause):
		if patrolBelow.MatchString(condition) && !patrolFreePercent.MatchString(condition) {
			return unclear
		}
		if hasPercent {
			// Patrol tells you about a disk at once, not after a while.
			if patrolTimeUnit.MatchString(condition) {
				return unclear
			}
			return watch(PatrolWatchSpec{Kind: PatrolWatchDisk, Threshold: percent})
		}
		if !patrolDiskFull.MatchString(clause) {
			return unclear
		}
		days, ok := patrolFillDays(clause)
		if !ok {
			return unclear
		}
		return watch(PatrolWatchSpec{Kind: PatrolWatchDiskFilling, Days: days})
	case patrolCPUNoun.MatchString(clause), patrolMemNoun.MatchString(clause):
		if patrolBelow.MatchString(condition) && !patrolFreePercent.MatchString(condition) {
			return unclear
		}
		if !hasPercent {
			if !patrolHighWords.MatchString(condition) {
				return unclear
			}
			percent = patrolWatchDefaultUsage
		}
		minutes, ok := patrolHoldMinutes(condition)
		if !ok {
			return unclear
		}
		kind := PatrolWatchCPU
		if patrolMemNoun.MatchString(clause) {
			kind = PatrolWatchMemory
		}
		return watch(PatrolWatchSpec{Kind: kind, Threshold: percent, Minutes: minutes})
	case patrolTempNoun.MatchString(clause):
		if patrolBelow.MatchString(condition) || !patrolHighWords.MatchString(condition) || patrolTimeUnit.MatchString(condition) {
			return unclear
		}
		celsius, ok := patrolLimitCelsius(condition)
		if !ok {
			return unclear
		}
		return watch(PatrolWatchSpec{Kind: PatrolWatchTemperature, Threshold: celsius})
	case patrolAsksIfRunning(clause, resourceName):
		return watch(PatrolWatchSpec{Kind: PatrolWatchRunning})
	default:
		return unclear
	}
}

func patrolAsksIfRunning(clause, resourceName string) bool {
	subject := patrolGenericSubject
	if strings.TrimSpace(resourceName) == "" {
		subject = `(?:` + subject + `|(?:any|some)thing|(?:any|one)\s+of\s+(?:it|them|these|this))`
	}
	if name := strings.TrimSpace(resourceName); name != "" {
		subject = `(?:` + subject + `|(?:the\s+)?` + regexp.QuoteMeta(name) + `(?:\s+(?:container|lxc|vm|server))?)`
	}
	down, err := regexp.Compile(`(?i)^(?:.*\b(?:if|when|whenever|before)\s+)?` + subject + `\s+` + patrolDownVerbs + `$`)
	if err != nil {
		return false
	}
	if down.MatchString(clause) {
		// "tell me if it is running" is the opposite question.
		lower := strings.ToLower(clause)
		return !strings.HasSuffix(lower, " is running") && !strings.HasSuffix(lower, " are running")
	}
	if up := patrolUpWords.FindStringSubmatch(clause); up != nil {
		only, err := regexp.Compile(`(?i)^` + subject + `$`)
		return err == nil && only.MatchString(up[1])
	}
	return false
}

func patrolLimitPercent(clause string) (float64, bool) {
	match := patrolPercent.FindStringSubmatch(clause)
	if match == nil {
		return 0, false
	}
	value, err := strconv.ParseFloat(match[1], 64)
	if err != nil || value > 100 {
		return 0, true
	}
	if patrolFreePercent.MatchString(clause) {
		value = 100 - value
	}
	// Usage can never be over 100, so that limit would never be reached.
	if value >= 100 {
		return 0, true
	}
	return value, true
}

func patrolFillDays(clause string) (int, bool) {
	match := patrolDays.FindStringSubmatch(clause)
	if match == nil {
		return patrolWatchDefaultFillDays, !patrolTimeUnit.MatchString(clause)
	}
	amount, ok := patrolReadCount(match[1])
	if !ok {
		return 0, false
	}
	count := int(amount)
	switch strings.ToLower(match[2]) {
	case "week":
		count *= 7
	case "month":
		count *= 30
	}
	return min(max(count, 1), patrolWatchMaxFillDays), true
}

// patrolHoldMinutes reads "for 10 minutes". A hold longer than Patrol keeps
// count of is refused rather than shortened.
func patrolHoldMinutes(clause string) (int, bool) {
	match := patrolDuration.FindStringSubmatch(clause)
	if match == nil {
		return patrolWatchDefaultMinutes, patrolVagueTime.MatchString(clause) || !patrolTimeUnit.MatchString(clause)
	}
	amount, ok := 0.5, true
	if !strings.EqualFold(match[1], "half an") {
		amount, ok = patrolReadCount(match[1])
	}
	if !ok {
		return 0, false
	}
	switch unit := strings.ToLower(match[2]); {
	case strings.HasPrefix(unit, "s"):
		amount /= 60
	case strings.HasPrefix(unit, "h"):
		amount *= 60
	}
	minutes := int(math.Ceil(amount))
	return max(minutes, 1), minutes <= patrolWatchMaxMinutes
}

func patrolLimitCelsius(clause string) (float64, bool) {
	// The limit comes after "over". A number before it, as in "vm 101", only
	// counts with a unit.
	match := patrolDegrees.FindStringSubmatch(patrolConditionOf(clause))
	if match == nil {
		if match = patrolDegrees.FindStringSubmatch(clause); match != nil && match[2]+match[3]+match[4] == "" && !strings.Contains(match[0], "deg") && !strings.Contains(match[0], "°") {
			match = nil
		}
	}
	if match == nil {
		return patrolWatchDefaultTemperature, true
	}
	value, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, false
	}
	if unit := strings.ToLower(match[2] + match[3] + match[4]); strings.HasPrefix(unit, "f") {
		value = math.Round((value - 32) * 5 / 9)
	}
	return value, value >= 20 && value <= 150
}

// mergePatrolInstructionParts drops a repeated watch and joins neighbouring
// parts Patrol could not read, so they are shown and saved as one request.
func mergePatrolInstructionParts(parts []PatrolInstructionPart) []PatrolInstructionPart {
	merged := make([]PatrolInstructionPart, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		if part.Kind == PatrolInstructionWatch {
			if brief := part.Watch.Brief(); seen[brief] {
				continue
			} else {
				seen[brief] = true
			}
		}
		if last := len(merged) - 1; last >= 0 && part.Kind == PatrolInstructionUnclear && merged[last].Kind == PatrolInstructionUnclear && !part.Forbids && !merged[last].Forbids {
			merged[last].Text += ", " + part.Text
			continue
		}
		merged = append(merged, part)
	}
	return merged
}

// patrolWatchForBrief returns the watch a saved instruction defines, when the
// whole of it is exactly one thing Patrol can watch without AI.
func patrolWatchForBrief(brief, resourceName string) (PatrolWatchSpec, bool) {
	parts := ReadPatrolInstruction(brief, resourceName)
	if len(parts) != 1 || parts[0].Kind != PatrolInstructionWatch {
		return PatrolWatchSpec{}, false
	}
	return *parts[0].Watch, true
}

// patrolEverythingWords are the words an instruction for everything may use.
// Any other word may name one machine, disk or folder, and checking all of them
// instead would not be what was asked.
var patrolEverythingWords = func() map[string]bool {
	words := make(map[string]bool)
	for _, word := range strings.Fields(`
		please tell let me know about alert warn notify ping message email if when whenever before the a an any all my
		it its this them these of one anything something everything anywhere somewhere that has have having
		is are isn t not be being been becomes become gets get getting goes go going stays stay runs run running
		stop stops stopped crash crashes crashed dies died down offline shuts suddenly ever unexpectedly for reason working nearly almost soon
		over above below under more less than past exceeds exceed reaches reach hits hit high too hot out low on in up to at least
		longer drops drop falls fall maxed maxes only percent per cent used use uses usage using full free left remaining spare available
		fill fills filled filling disk disks drive drives storage space filesystem filesystems file system systems volume volumes
		cpu processor memory ram temperature temperatures temp temps overheat overheats overheating
		degree degrees c f celsius fahrenheit
		half couple two three four five six seven eight nine ten fifteen twenty thirty few bit while long time some several
		s second seconds m min mins minute minutes h hr hrs hour hours day days week weeks month months`) {
		words[word] = true
	}
	return words
}()

var patrolWord = regexp.MustCompile(`\p{L}+`)

// patrolWatchForEverything is patrolWatchForBrief for an instruction that names
// no resources. It must not name one in its words either.
func patrolWatchForEverything(brief string) (PatrolWatchSpec, bool) {
	spec, ok := patrolWatchForBrief(brief, "")
	if !ok || spec.readsApp() {
		return spec, ok
	}
	for _, word := range patrolWord.FindAllString(strings.ToLower(brief), -1) {
		if !patrolEverythingWords[word] {
			return PatrolWatchSpec{}, false
		}
	}
	return spec, true
}
