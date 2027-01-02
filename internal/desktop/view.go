package desktop

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// view is everything the window shows except times, which the page writes in
// the person's locale. The page works nothing out.
type view struct {
	Lang    string            `json:"lang"`
	Locale  string            `json:"locale"`
	Words   map[string]string `json:"words"`
	Setup   *setupView        `json:"setup,omitempty"` // then the page shows nothing else
	Empty   *emptyView        `json:"empty,omitempty"`
	Sizes   *sizesView        `json:"sizes,omitempty"`
	Trouble *troubleView      `json:"trouble,omitempty"`
	Fold    foldView          `json:"fold"`
	Status  *statusView       `json:"status,omitempty"`
	Read    string            `json:"read"`
	Written string            `json:"written"`
}

type emptyView struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

type sizesView struct {
	Saved    string  `json:"saved"`
	OnDisk   string  `json:"onDisk"`
	Original string  `json:"original"`
	Usage    string  `json:"usage"`
	Share    float64 `json:"share"` // on disk / original, for the strip
}

type troubleView struct {
	Health  string `json:"health"`
	Line    string `json:"line"`
	Advice  string `json:"advice"`
	Details string `json:"details,omitempty"`
	// Export offers the diagnostics, and More is a second line of advice.
	Export bool   `json:"export,omitempty"`
	More   string `json:"more,omitempty"`
}

type foldView struct {
	On      bool         `json:"on"`
	State   string       `json:"state"`
	Folded  string       `json:"folded"`
	Problem string       `json:"problem"`
	Choices []choiceView `json:"choices"`
	// Compression is Codex's own, which works against folding.
	Compression *compressionView `json:"compression,omitempty"`
}

type choiceView struct {
	ID      string       `json:"id"`
	Label   string       `json:"label"`
	Value   string       `json:"value"`
	Options []optionView `json:"options"`
}

type optionView struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type statusView struct {
	Health string     `json:"health"`
	Text   string     `json:"text"`
	Parts  []partView `json:"parts"`
}

type partView struct {
	Name   string `json:"name"`
	Health string `json:"health"`
	Text   string `json:"text"`
	Detail string `json:"detail"`
}

var partWords = [...]string{Healthy: "statusHealthy", Unknown: "statusUnknown", Recovering: "statusRecovering", Failed: "blockedPart"}

// status is the state as a whole in a few words.
func (l Language) status(state snapshot) string {
	switch {
	case state.blocked():
		return l.text("blockedTitle")
	case state.Health == Failed:
		return l.text("statusAttention")
	default:
		return l.text(partWords[state.Health])
	}
}

func (l Language) view(state snapshot) view {
	shown := view{Lang: l.Tag, Locale: l.Locale, Words: wordTables[l.Tag], Fold: l.fold(state)}
	shown.Read, shown.Written = l.speeds(state.Read, state.Written)
	if state.Sizes != nil {
		shown.Sizes = l.sizes(*state.Sizes)
	}
	if !state.Connected {
		shown.Sizes = nil
		shown.Empty = &emptyView{l.text("unconnectedTitle"), l.text("unconnectedDetail")}
		return shown
	}
	switch {
	case state.Sizes == nil:
		shown.Empty = &emptyView{Title: l.text("noComponents")}
	case state.Sizes.Original == 0:
		// Zero of zero says nothing. When it will be more does.
		shown.Sizes = nil
		shown.Empty = &emptyView{Title: l.text("nothingFolded"), Detail: l.whenFoldingBegins(state.Settings)}
	}
	shown.Trouble = l.trouble(state)
	status := &statusView{Health: state.Health.String(), Text: l.status(state)}
	for _, one := range state.Parts {
		status.Parts = append(status.Parts, partView{l.text(one.Name), one.Health.String(), l.text(partWords[one.Health]), one.Detail})
	}
	shown.Status = status
	return shown
}

// whenFoldingBegins is nothing when it does not begin by itself, or only for
// sessions a person archives.
func (l Language) whenFoldingBegins(settings Settings) string {
	if !settings.Enabled || settings.ArchivedOnly {
		return ""
	}
	return l.text("nothingFoldedDetail", l.text(idleWords[settings.Idle]))
}

var idleWords = map[string]string{"1h": "rangeOneHour", "6h": "durationSixHours", "24h": "durationOneDay"}

func (l Language) sizes(s sizes) *sizesView {
	original, onDisk := sizeText(s.Original), sizeText(s.OnDisk)
	share := 1.0
	if s.Original > 0 {
		share = math.Min(1, float64(s.OnDisk)/float64(s.Original))
	}
	return &sizesView{Saved: sizeText(s.Saved()), OnDisk: onDisk, Original: original, Usage: l.text("panelUsage", original, onDisk), Share: share}
}

func (l Language) speeds(read, written *float64) (string, string) {
	if read == nil || written == nil {
		return "", ""
	}
	return rateText(*read), rateText(*written)
}

// notice is what a person is told once, when a failure begins.
func (l Language) notice(state snapshot) (title, text string) {
	if state.Problem == "disk" {
		return l.text("incidentTitle"), l.line(state)
	}
	return l.text("blockedTitle"), l.blockedAdvice(state)
}

func (l Language) blockedAdvice(state snapshot) string {
	if state.Missing != "" {
		return l.text("blockedPackage", state.Missing)
	}
	return l.text("blockedBody")
}

// line says in a few words what is wrong.
func (l Language) line(state snapshot) string {
	switch {
	case state.Problem == "disk":
		return l.text("diskSpaceExhausted")
	case state.Health == Failed:
		return l.text("blockedTitle")
	default:
		return l.text("statusSummaryRecovering")
	}
}

func (l Language) trouble(state snapshot) *troubleView {
	if state.Health < Recovering {
		return nil
	}
	shown := &troubleView{Health: state.Health.String(), Line: l.line(state)}
	switch {
	case state.Problem == "disk":
		shown.Advice, shown.Details = l.text("diskSpaceFreeRecommendation"), l.text("diskSpaceImpact")
	case state.Health == Failed:
		shown.Advice, shown.More, shown.Export = l.blockedAdvice(state), l.text("blockedDetail"), true
	case state.Problem == "sessions":
		shown.Advice = l.text("managedStatusChannelWaitRecommendation")
		shown.Details = l.text("managedStatusChannelReason") + "\n\n" + l.text("managedStatusChannelImpact")
	default:
		shown.Advice = l.text("daemonStatusChannelWaitRecommendation")
		shown.Details = l.text("daemonStatusChannelReason") + "\n\n" + l.text("supervisorFailureImpact")
	}
	return shown
}

func (l Language) fold(state snapshot) foldView {
	settings := state.Settings
	scope := "idle"
	if settings.ArchivedOnly {
		scope = "archived"
	}
	shown := foldView{On: settings.Enabled, State: l.foldState(state), Problem: l.foldProblem(state)}
	folded := 0
	if state.Sessions != nil {
		folded = *state.Sessions
	}
	if state.Progress != nil && state.Progress.ManagedCount > 0 {
		folded = state.Progress.ManagedCount
	}
	if folded > 0 {
		shown.Folded = groupDigits(int64(folded))
	}
	batches := []optionView{{"0", l.text("autoFoldBatchAutomatic")}}
	for _, count := range batchChoices[1:] {
		batches = append(batches, optionView{strconv.Itoa(count), l.text("autoFoldBatchCountFormat", count)})
	}
	shown.Choices = []choiceView{
		{"scope", l.text("autoFoldScope"), scope, []optionView{{"archived", l.text("autoFoldScopeArchived")}, {"idle", l.text("autoFoldScopeArchivedAndIdle")}}},
		{"idle", l.text("autoFoldIdleFor"), settings.Idle, []optionView{{"1h", l.text("rangeOneHour")}, {"6h", l.text("durationSixHours")}, {"24h", l.text("durationOneDay")}}},
		{"interval", l.text("autoFoldCheckInterval"), settings.Interval, []optionView{{"5m", l.text("durationFiveMinutes")}, {"30m", l.text("durationThirtyMinutes")}, {"1h", l.text("rangeOneHour")}, {"2h", l.text("durationTwoHours")}}},
		{"batch", l.text("autoFoldBatch"), strconv.Itoa(settings.Batch), batches},
	}
	return shown
}

// foldState is the few words beside the switch. Off and idle need none.
func (l Language) foldState(state snapshot) string {
	if state.Unsaved {
		return l.text("panelSaveFailed")
	}
	progress := state.Progress
	if progress == nil || needsReview(progress) {
		return ""
	}
	if progress.LastError != "" {
		if progress.ErrorKind == "budget" {
			return l.text("panelWaitingSpace")
		}
		return l.text("panelRetryLater")
	}
	if !progress.working() {
		return ""
	}
	if progress.WaitingKnown && progress.WaitingCount > 0 {
		return l.text("panelFoldingLeft", progress.WaitingCount)
	}
	return l.text("autoFoldFolding")
}

// needsReview means folding has stopped for something that will not clear by
// itself.
func needsReview(progress *foldProgress) bool {
	return progress != nil && (progress.ErrorKind == "configuration" || progress.LastError != "" && progress.ErrorKind == "storage")
}

func (l Language) foldProblem(state snapshot) string {
	progress := state.Progress
	switch {
	case state.Unsaved:
		return l.text("autoFoldSaveFailed")
	case progress == nil:
		return ""
	case progress.ErrorKind == "configuration":
		return l.text("autoFoldConfigurationError")
	case progress.LastError == "":
		return ""
	case progress.ErrorKind == "budget":
		return l.text("autoFoldWaitingSpace")
	case progress.ErrorKind == "storage":
		return l.text("autoFoldStorageNeedsReview")
	default:
		return l.text("autoFoldRetry")
	}
}

// historyView is the second page. Heights are shares of the chart's height.
type historyView struct {
	Range     string         `json:"range"`
	Points    []pointView    `json:"points"`
	SizeMarks []markView     `json:"sizeMarks"`
	RateMarks []markView     `json:"rateMarks"`
	Incidents []incidentView `json:"incidents"`
}

type pointView struct {
	At       int64    `json:"at"`
	Original string   `json:"original"`
	OnDisk   string   `json:"onDisk"`
	O        float64  `json:"o"`
	D        float64  `json:"d"`
	Read     string   `json:"read"`
	Written  string   `json:"written"`
	R        *float64 `json:"r,omitempty"`
	W        *float64 `json:"w,omitempty"`
}

type markView struct {
	Height float64 `json:"height"`
	Label  string  `json:"label"`
}

type incidentView struct {
	Since int64  `json:"since"`
	Lasts string `json:"lasts"` // empty while it goes on
}

var historyRanges = map[string]time.Duration{"hour": time.Hour, "day": 24 * time.Hour, "week": 7 * 24 * time.Hour, "month": historyAge}

func (l Language) history(h *history, name string, now time.Time) historyView {
	span, ok := historyRanges[name]
	if !ok {
		name, span = "day", historyRanges["day"]
	}
	samples := h.between(now, span, 240)
	top, fastest := 1.0, 0.0
	for _, one := range samples {
		top = max(top, float64(one.Original))
		if one.Read != nil && one.Written != nil {
			fastest = max(fastest, *one.Read, *one.Written)
		}
	}
	top, fastest = top*1.1, max(1024, fastest*1.15)
	shown := historyView{
		Range: name, Points: []pointView{}, Incidents: []incidentView{},
		SizeMarks: marks(top, func(v float64) string { return sizeText(int64(v)) }),
		RateMarks: marks(fastest, rateText),
	}
	for _, one := range samples {
		point := pointView{
			At: one.At, Original: sizeText(one.Original), OnDisk: sizeText(one.OnDisk),
			O: float64(one.Original) / top, D: float64(one.OnDisk) / top,
		}
		if one.Read != nil && one.Written != nil {
			r, w := *one.Read/fastest, *one.Written/fastest
			point.R, point.W = &r, &w
			point.Read, point.Written = l.speeds(one.Read, one.Written)
		}
		shown.Points = append(shown.Points, point)
	}
	for _, one := range slices.Backward(h.Incidents) {
		if one.Recovered != 0 && one.Recovered < now.Add(-span).UnixMilli() || len(shown.Incidents) == 8 {
			continue
		}
		lasts := ""
		if one.Recovered != 0 {
			lasts = l.duration(time.Duration(one.Recovered-one.Since) * time.Millisecond)
		}
		shown.Incidents = append(shown.Incidents, incidentView{one.Since, lasts})
	}
	return shown
}

// marks puts two or three round values on an axis.
func marks(top float64, label func(float64) string) []markView {
	raw := top / 3
	power := math.Pow(10, math.Floor(math.Log10(raw)))
	step := 10 * power
	for _, factor := range []float64{1, 2, 2.5, 5} {
		if factor*power >= raw*0.8 {
			step = factor * power
			break
		}
	}
	var shown []markView
	for value := step; value <= top; value += step {
		shown = append(shown, markView{value / top, label(value)})
	}
	return shown
}

// duration is 12m 5s or 1h 2m, as macOS writes it in each language.
func (l Language) duration(span time.Duration) string {
	units := map[string][3]string{"en": {"h", "m", "s"}, "zh-CN": {"小时", "分钟", "秒"}, "zh-TW": {"時", "分", "秒"}}[l.Tag]
	seconds := int64(max(span, 0) / time.Second)
	values := [3]int64{seconds / 3600, seconds / 60 % 60, seconds % 60}
	if values[0] > 0 {
		values[2] = 0
	}
	var words []string
	for index, value := range values {
		if value > 0 {
			words = append(words, strconv.FormatInt(value, 10)+units[index])
		}
	}
	if len(words) == 0 {
		return "0" + units[2]
	}
	separator := ""
	if l.Tag == "en" {
		separator = " "
	}
	return strings.Join(words, separator)
}

// menuItem is a line of the tray menu. One without an action only says
// something.
type menuItem struct {
	Text      string
	Action    string // open, fold or quit
	Checkable bool
	Checked   bool
	Separator bool
}

// menu is the quick look: the space saved, what needs attention, the switch
// and the way to the rest.
func (l Language) menu(state snapshot) []menuItem {
	separator := menuItem{Separator: true}
	var items []menuItem
	switch {
	case !state.Connected:
		items = append(items, menuItem{Text: l.text("unconnectedTitle"), Action: "open"}, separator)
	case state.Sizes == nil:
		items = append(items, menuItem{Text: l.text("noComponents")}, separator)
	case state.Sizes.Original == 0:
		items = append(items, menuItem{Text: l.text("nothingFolded"), Action: "open"}, separator)
	default:
		sizes := l.sizes(*state.Sizes)
		items = append(items, menuItem{Text: l.text("spaceSaved") + " " + sizes.Saved, Action: "open"}, menuItem{Text: sizes.Usage}, separator)
	}
	if state.Connected {
		switch state.Health {
		case Failed:
			items = append(items, menuItem{Text: l.status(state) + " · " + l.text("panelReview"), Action: "open"}, separator)
		case Recovering:
			items = append(items, menuItem{Text: l.text("statusRecovering")}, separator)
		case Unknown:
			items = append(items, menuItem{Text: l.text("components") + " · " + l.text("statusUnknown")}, separator)
		}
		fold := menuItem{Text: l.text("autoFold"), Action: "fold", Checkable: true, Checked: state.Settings.Enabled}
		if words := l.foldState(state); words != "" {
			fold.Text += " · " + words
		}
		items = append(items, fold)
		if needsReview(state.Progress) && !state.Unsaved {
			items = append(items, menuItem{Text: l.text("autoFold") + " · " + l.text("panelReview"), Action: "open"})
		}
		items = append(items, separator)
	}
	return append(items, menuItem{Text: l.text("openDashboard"), Action: "open"}, menuItem{Text: l.text("quit"), Action: "quit"})
}

// tooltip is what the tray icon says when the pointer rests on it.
func (l Language) tooltip(state snapshot) string {
	switch {
	case !state.Connected:
		return l.text("unconnectedTitle")
	case state.Health >= Recovering:
		return l.line(state)
	case state.Sizes == nil:
		return l.text("noComponents")
	case state.Sizes.Original == 0:
		return l.text("nothingFolded")
	default:
		return l.text("spaceSaved") + " " + sizeText(state.Sizes.Saved())
	}
}
