// 量表与施测的领域模型。对位 Java 的 psych-common 里 common/assessment 与 common/port/AssessmentStore。
//
// 一条贯穿全部代码的边界：**量表是数据，不是代码**。
// 阈值、题干、选项、安全条目都从 config/instruments/*.json 来，
// 加一份 GAD-7 不需要改这里任何一行；改一次分档也不需要发版。
package domain

import (
	"regexp"
	"strings"
	"time"
)

// ---- 量表定义 ----

// AnswerOption 是一个可选档位。Ordinal 是计分用的序数，Code 是 LOINC 答案编码。
// Cues 是"用户可能怎么说"的同义词，供自由描述映射用——放配置里而不是写进代码。
type AnswerOption struct {
	Code    string   `json:"code"`
	Label   string   `json:"label"`
	Ordinal int      `json:"ordinal"`
	Cues    []string `json:"cues,omitempty"`
}

// Item 是一道题。Required 与 Scored 是两件事：必答不计分、计分不强制的题都存在。
// Safety 非空表示"答出任何非零档都要进安全流程"，且必须同时 Required。
type Item struct {
	LinkID   string `json:"linkId"`
	ItemCode string `json:"itemCode"`
	Text     string `json:"text"`
	Required bool   `json:"required"`
	Scored   bool   `json:"scored"`
	Reverse  bool   `json:"reverse"`
	Safety   string `json:"safety"`
}

// SafetyItem 判断这道题的答案是否要进安全流程。
func (i Item) SafetyItem() bool { return strings.TrimSpace(i.Safety) != "" }

// Scoring 是计分方式。目前只有求和，留 Type 是为了将来加子量表。
type Scoring struct {
	Type      string `json:"type"`
	TotalCode string `json:"totalCode"`
}

// Band 是一档结果。Evidence 是必填：阈值必须能指回某篇文献的某张表。
type Band struct {
	Code     string `json:"code"`
	Label    string `json:"label"`
	Max      int    `json:"max"`
	Evidence string `json:"evidence"`
}

// Instrument 是一份量表的定义。它是数据：可版本化、可审核、可回溯。
type Instrument struct {
	Code          string         `json:"code"`
	Version       string         `json:"version"`
	Locale        string         `json:"locale"`
	Title         string         `json:"title"`
	Source        string         `json:"source"`
	AnswerOptions []AnswerOption `json:"answerOptions"`
	Items         []Item         `json:"items"`
	Scoring       Scoring        `json:"scoring"`
	Bands         []Band         `json:"bands"`
}

// MaxOrdinal 是序数上限，反向计分用 Max - Ordinal 换算。
func (in Instrument) MaxOrdinal() int {
	max := 0
	for _, o := range in.AnswerOptions {
		if o.Ordinal > max {
			max = o.Ordinal
		}
	}
	return max
}

// MaxTotal 是理论最高总分。
func (in Instrument) MaxTotal() int {
	n := 0
	for _, it := range in.Items {
		if it.Scored {
			n++
		}
	}
	return n * in.MaxOrdinal()
}

// Item 按 linkId 找题。
func (in Instrument) Item(linkID string) (Item, bool) {
	for _, it := range in.Items {
		if it.LinkID == linkID {
			return it, true
		}
	}
	return Item{}, false
}

// SafetyItems 是全部安全条目。
func (in Instrument) SafetyItems() []Item {
	out := make([]Item, 0, 1)
	for _, it := range in.Items {
		if it.SafetyItem() {
			out = append(out, it)
		}
	}
	return out
}

// BandFor 找出总分落在哪一档（按上限升序的第一档）。
func (in Instrument) BandFor(total int) (Band, bool) {
	for _, b := range in.Bands {
		if total <= b.Max {
			return b, true
		}
	}
	return Band{}, false
}

// Band 按编码找档位。
func (in Instrument) Band(code string) (Band, bool) {
	for _, b := range in.Bands {
		if b.Code == code {
			return b, true
		}
	}
	return Band{}, false
}

// BandRange 返回某一档的分值区间，如 "10-14"。
// 由相邻两档的上限推出来，改阈值之后区间自动跟着变，不会与档位脱节。
func (in Instrument) BandRange(code string) string {
	for i, b := range in.Bands {
		if b.Code != code {
			continue
		}
		lower := 0
		if i > 0 {
			lower = in.Bands[i-1].Max + 1
		}
		if lower == b.Max {
			return itoa(lower)
		}
		return itoa(lower) + "-" + itoa(b.Max)
	}
	return ""
}

// LabelOf 把序数翻回文案。
func (in Instrument) LabelOf(ordinal int) string {
	for _, o := range in.AnswerOptions {
		if o.Ordinal == ordinal {
			return o.Label
		}
	}
	return "—"
}

// ---- 施测 ----

// 施测状态。
const (
	RunOpen      = "open"
	RunPartial   = "partial"
	RunSubmitted = "submitted"
	RunExpired   = "expired"
	RunCancelled = "cancelled"

	// RunSafetyHold 是第 9 题答出非零之后的标记。它只产生一个后果：后台看得见、要走转介。
	RunSafetyHold = "hold"

	PurposePre        = "pre"
	PurposePost       = "post"
	PurposeStandalone = "standalone"
)

// AssessmentRun 是一次施测。
//
// 它是状态机而不是一张结果表：Open 期间可逐题改答案，Submitted 之后一律只读——
// 改了就等于改了测量结果。TotalScore / BandCode 在提交那一刻写成死值，
// 阈值以后调整，历史报告仍然显示当时的判定。
type AssessmentRun struct {
	ID                string     `json:"id"`
	InstrumentCode    string     `json:"instrumentCode"`
	InstrumentVersion string     `json:"instrumentVersion"`
	OwnerID           string     `json:"ownerId"`
	AccountID         string     `json:"accountId,omitempty"`
	Purpose           string     `json:"purpose"`
	Status            string     `json:"status"`
	TotalScore        *int       `json:"totalScore,omitempty"`
	BandCode          string     `json:"bandCode,omitempty"`
	SafetyStatus      string     `json:"safetyStatus,omitempty"`
	SafetyItem        string     `json:"safetyItem,omitempty"`
	StartedAt         time.Time  `json:"startedAt"`
	SubmittedAt       *time.Time `json:"submittedAt,omitempty"`
	ExpiresAt         *time.Time `json:"expiresAt,omitempty"`
}

// Submitted 判断是否已提交。
func (r AssessmentRun) Submitted() bool { return r.Status == RunSubmitted }

// SafetyTriggered 判断这一轮是否命中安全条目。
func (r AssessmentRun) SafetyTriggered() bool { return r.SafetyStatus == RunSafetyHold }

// Editable 判断此刻还能不能作答：已提交、已取消、已过期都不能。
func (r AssessmentRun) Editable(now time.Time) bool {
	if r.Submitted() || r.Status == RunCancelled || r.Status == RunExpired {
		return false
	}
	return r.ExpiresAt == nil || r.ExpiresAt.After(now)
}

// AssessmentAnswer 是一次逐题作答。
// RawAnswer 与 EvidenceSpan 只在对话式施测时有值，后者必须是前者的子串（服务层校验）。
type AssessmentAnswer struct {
	RunID        string    `json:"runId"`
	LinkID       string    `json:"linkId"`
	ItemCode     string    `json:"itemCode"`
	Ordinal      int       `json:"ordinal"`
	RawAnswer    string    `json:"rawAnswer,omitempty"`
	EvidenceSpan string    `json:"evidenceSpan,omitempty"`
	Source       string    `json:"source"`
	AnsweredAt   time.Time `json:"answeredAt"`
}

// 作答来源。
const (
	SourceManual       = "manual"
	SourceConversation = "conversation"
)

// InstrumentReview 是一次量表签字。签字是发布的门，不是流程里的提醒。
type InstrumentReview struct {
	Code         string    `json:"code"`
	Version      string    `json:"version"`
	Decision     string    `json:"decision"`
	OperatorName string    `json:"operatorName"`
	Note         string    `json:"note,omitempty"`
	ReviewedAt   time.Time `json:"reviewedAt"`
}

// 签字决定。
const (
	ReviewApprove = "approve"
	ReviewReject  = "reject"
)

// Approved 判断这份签字是否放行。
func (r InstrumentReview) Approved() bool { return r.Decision == ReviewApprove }

// AssessmentShareLink 是报告的一次性链接。只存 token 的 SHA-256。
type AssessmentShareLink struct {
	TokenHash   string     `json:"-"`
	RunID       string     `json:"runId"`
	OwnerUserID string     `json:"ownerUserId"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   time.Time  `json:"expiresAt"`
	UsedAt      *time.Time `json:"usedAt,omitempty"`
	RevokedAt   *time.Time `json:"revokedAt,omitempty"`
}

// Usable 判断这条链接此刻能不能打开：过期、已用、已撤销都表现为"不再可用"，不区分原因。
func (l AssessmentShareLink) Usable(now time.Time) bool {
	return l.UsedAt == nil && l.RevokedAt == nil && l.ExpiresAt.After(now)
}

// MoodCheck 是一次不依附会话的情绪自评（从房间里搬出来的那一个）。
type MoodCheck struct {
	OwnerID   string    `json:"ownerId"`
	AccountID string    `json:"accountId,omitempty"`
	Score     int       `json:"score"`
	At        time.Time `json:"at"`
}

// ---- 计分 ----

// ScoreResult 是一次计分的结果。
//
// Total 只在 Complete 为真时有意义：缺题时它只是已答部分的合计，
// 拿它去查分档会得出"比实际更轻"的结论，所以 Band 此时为零值。
type ScoreResult struct {
	Total     int
	Band      Band
	HasBand   bool
	SafetyHit []Item
	Missing   []string
}

// Complete 判断必答题是否答全。
func (r ScoreResult) Complete() bool { return len(r.Missing) == 0 }

// SafetyTriggered 判断是否有安全条目被答出来。
func (r ScoreResult) SafetyTriggered() bool { return len(r.SafetyHit) > 0 }

// Score 是纯函数：不碰数据库、不调模型、不看身份。
//
// 与"把未作答的题 continue 掉再累加"的关键差别：缺任何一条必答题都算不完整，
// 调用方必须拒绝提交——少答几题反而"更健康"，是这类模块最容易出的事故。
func Score(in Instrument, answers map[string]int) ScoreResult {
	maxOrdinal := in.MaxOrdinal()
	var missing []string
	total := 0
	for _, it := range in.Items {
		raw, ok := answers[it.LinkID]
		if !ok {
			if it.Required {
				missing = append(missing, it.LinkID)
			}
			continue
		}
		if !it.Scored {
			continue
		}
		if it.Reverse {
			total += maxOrdinal - raw
		} else {
			total += raw
		}
	}

	// 安全条目按原序数判断，不按反向换算后的值：安全语义跟着题目走，
	// 不能被计分技巧翻转。
	hit := make([]Item, 0, 1)
	for _, it := range in.SafetyItems() {
		if raw, ok := answers[it.LinkID]; ok && raw > 0 {
			hit = append(hit, it)
		}
	}

	res := ScoreResult{Total: total, SafetyHit: hit, Missing: missing}
	if len(missing) == 0 {
		if band, ok := in.BandFor(total); ok {
			res.Band, res.HasBand = band, true
		}
	}
	return res
}

// ValidOrdinal 校验序数是否落在选项范围内。
func ValidOrdinal(in Instrument, ordinal int) bool {
	for _, o := range in.AnswerOptions {
		if o.Ordinal == ordinal {
			return true
		}
	}
	return false
}

// ---- 校验 ----

var (
	instrCodePattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	instrVersionPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
)

// ValidateInstrument 是发布前的结构校验。一条不通过就不许入库。
//
// 为什么比流程画布那次更严：流程错了用户能感觉到（走不下去），
// 量表错了用户感觉不到——分数照样出、档位照样显示，只是它是错的。
func ValidateInstrument(in Instrument) []string {
	var errs []string
	if !instrCodePattern.MatchString(in.Code) {
		errs = append(errs, "code 必须是小写字母/数字/连字符，且不超过 48 字符："+in.Code)
	}
	if !instrVersionPattern.MatchString(in.Version) {
		errs = append(errs, "version 必须是数字（可带点），例如 1 或 1.1："+in.Version)
	}
	if strings.TrimSpace(in.Title) == "" {
		errs = append(errs, "title 不能为空")
	}
	if strings.TrimSpace(in.Source) == "" {
		errs = append(errs, "source 不能为空：收录标准要求每个条目与阈值都能指回文献")
	}

	if len(in.AnswerOptions) < 2 {
		errs = append(errs, "至少要有两个选项")
	} else {
		codes := map[string]bool{}
		for i, o := range in.AnswerOptions {
			if strings.TrimSpace(o.Label) == "" {
				errs = append(errs, "第 "+itoa(i+1)+" 个选项缺少文案")
			}
			if o.Ordinal != i {
				errs = append(errs, "选项序数必须从 0 连续递增：第 "+itoa(i+1)+" 个是 "+
					itoa(o.Ordinal)+"，应为 "+itoa(i))
			}
			if o.Code != "" {
				if codes[o.Code] {
					errs = append(errs, "选项编码重复："+o.Code)
				}
				codes[o.Code] = true
			}
		}
	}

	if len(in.Items) == 0 {
		errs = append(errs, "量表至少要有一道题")
	} else {
		linkIDs := map[string]bool{}
		scored := 0
		for i, it := range in.Items {
			where := "第 " + itoa(i+1) + " 题"
			if strings.TrimSpace(it.LinkID) == "" {
				errs = append(errs, where+"缺少 linkId")
			} else if linkIDs[it.LinkID] {
				errs = append(errs, "linkId 重复："+it.LinkID)
			}
			linkIDs[it.LinkID] = true
			if strings.TrimSpace(it.Text) == "" {
				errs = append(errs, where+"（"+it.LinkID+"）缺少题干")
			}
			if strings.TrimSpace(it.ItemCode) == "" {
				errs = append(errs, where+"（"+it.LinkID+"）缺少条目编码：无法与外部量表对齐")
			}
			if it.Scored {
				scored++
			}
			if it.SafetyItem() {
				if it.Safety != "hold" {
					errs = append(errs, where+"（"+it.LinkID+"）的 safety 只支持 hold，实际是 "+it.Safety)
				}
				if !it.Required {
					errs = append(errs, where+"（"+it.LinkID+"）是安全题，必须 required：允许跳过等于允许漏判")
				}
			}
		}
		if scored == 0 {
			errs = append(errs, "没有任何计分题，总分永远是 0")
		}
	}

	if in.Scoring.Type != "sum" {
		errs = append(errs, "暂只支持求和计分，实际是："+in.Scoring.Type)
	}
	if strings.TrimSpace(in.Scoring.TotalCode) == "" {
		errs = append(errs, "缺少总分编码（如 LOINC 44261-6）")
	}

	if len(in.Bands) == 0 {
		errs = append(errs, "缺少分档，分数没法解释")
	} else {
		codes := map[string]bool{}
		previous := -1
		for i, b := range in.Bands {
			where := "第 " + itoa(i+1) + " 档"
			if strings.TrimSpace(b.Code) == "" {
				errs = append(errs, where+"缺少 code")
			} else if codes[b.Code] {
				errs = append(errs, "分档 code 重复："+b.Code)
			}
			codes[b.Code] = true
			if strings.TrimSpace(b.Label) == "" {
				errs = append(errs, where+"（"+b.Code+"）缺少档位名称")
			}
			if strings.TrimSpace(b.Evidence) == "" {
				errs = append(errs, where+"（"+b.Code+"）缺少出处：阈值必须能指回文献")
			}
			if b.Max <= previous {
				errs = append(errs, where+"（"+b.Code+"）的上限必须严格递增："+
					itoa(b.Max)+" 不大于前一档 "+itoa(previous))
			}
			previous = b.Max
		}
		if last := in.Bands[len(in.Bands)-1].Max; last != in.MaxTotal() {
			errs = append(errs, "最后一档上限应为理论最高分 "+itoa(in.MaxTotal())+
				"，实际是 "+itoa(last)+"：否则最高分落在档外")
		}
	}
	return errs
}

// ---- 自由描述 → 档位 ----

// Interpretation 是一句自由描述映射出来的建议档位。
// Ordinal 是建议值，Span 是命中的原话片段（必须能在原句里原样找到），
// Confident 为假时要反问，而不是取最大值蒙一个。
type Interpretation struct {
	Ordinal   int    `json:"ordinal"`
	Label     string `json:"label"`
	Span      string `json:"span"`
	Confident bool   `json:"confident"`
	Ask       string `json:"ask,omitempty"`
}

// 配置里没写 cues 时的兜底：中文频次词，按 PHQ-9 的四档锚点。
var fallbackCues = map[int]*regexp.Regexp{
	3: regexp.MustCompile(`每天|天天|几乎每[一天天]|每一天|整[夜天]|一直|总是|无时无刻|天天都`),
	2: regexp.MustCompile(`一半|大半|多数|经常|常常|很多时[候天]|好多天|不少天|超过一半|大部分时[候间]`),
	1: regexp.MustCompile(`几天|有时候|偶尔|有时|几次|两三[天次]|有一阵|时不时|个别时[候天]`),
	0: regexp.MustCompile(`没有|从没|从不|不会|根本不|完全没|一点也|压根|压根儿没`),
}

// 中文里"不"常作为程度词的一部分，这些不算否定。
var notNegation = regexp.MustCompile(`差不多|不少|不停|不断|不仅|不但|不光|不止|不得不|不由得`)

var negationWord = regexp.MustCompile(`不|没|无|并非|而非`)

const negationWindow = 6

// Interpret 用规则把一句话映射到某一档，**不用模型**。
//
// 规则来自量表配置的 answerOptions[].cues：换一份量表、或换一种锚点
// （频次 → 困难程度），要改的是配置，不是这里。
func Interpret(in Instrument, text string) (Interpretation, bool) {
	normalized := strings.TrimSpace(text)
	if normalized == "" {
		return Interpretation{}, false
	}
	runes := []rune(normalized)
	if len(runes) > 200 {
		runes = runes[:200]
		normalized = string(runes)
	}

	type hit struct {
		ordinal int
		span    string
	}
	hits := make([]hit, 0, 4)
	for _, o := range in.AnswerOptions {
		if span, ok := firstCue(normalized, o); ok {
			hits = append(hits, hit{ordinal: o.Ordinal, span: span})
		}
	}
	if len(hits) == 0 {
		return Interpretation{}, false
	}

	best := hits[0]
	distinct := map[int]bool{}
	for _, h := range hits {
		if h.ordinal > best.ordinal {
			best = h
		}
		distinct[h.ordinal] = true
	}
	confident := len(distinct) == 1

	label := "第 " + itoa(best.ordinal+1) + " 档"
	for _, o := range in.AnswerOptions {
		if o.Ordinal == best.ordinal {
			label = o.Label
			break
		}
	}
	out := Interpretation{Ordinal: best.ordinal, Label: label, Span: best.span, Confident: confident}
	if !confident {
		out.Ask = "这句话里出现了两种说法（比如“偶尔”和“几乎每天”）。你更倾向哪一种？直接点上面的选项更准。"
	}
	return out, true
}

// firstCue 在选项自己的 cues 里找命中的片段；否定判断必须先于匹配：
// "不是每天，只是偶尔"里，前半句不能算"每天"。
func firstCue(text string, option AnswerOption) (string, bool) {
	cues := option.Cues
	if len(cues) == 0 && strings.TrimSpace(option.Label) != "" {
		cues = []string{option.Label}
	}
	if len(cues) > 0 {
		for _, cue := range cues {
			cue = strings.TrimSpace(cue)
			if cue == "" {
				continue
			}
			if span, ok := firstUnnegated(text, regexp.MustCompile(regexp.QuoteMeta(cue))); ok {
				return span, true
			}
		}
	}
	if re, ok := fallbackCues[option.Ordinal]; ok {
		return firstUnnegated(text, re)
	}
	return "", false
}

func firstUnnegated(text string, re *regexp.Regexp) (string, bool) {
	runes := []rune(text)
	for _, loc := range re.FindAllStringIndex(text, -1) {
		// 把字节偏移换算成字符下标：否定窗口是按"字"数的，不是按字节。
		start := len([]rune(text[:loc[0]]))
		if !negated(runes, start) {
			return text[loc[0]:loc[1]], true
		}
	}
	return "", false
}

func negated(runes []rune, start int) bool {
	from := start - negationWindow
	if from < 0 {
		from = 0
	}
	window := string(runes[from:start])
	// 先把"差不多 / 不少 / 不停 / 不仅"里的"不"摘掉：它们是程度词，不是否定词。
	// 不摘的话，"差不多每天"会被判成"不是每天"——这类规则最典型的误判。
	cleaned := notNegation.ReplaceAllString(window, "")
	return negationWord.MatchString(cleaned)
}
