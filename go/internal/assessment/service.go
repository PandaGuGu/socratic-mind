package assessment

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/storage"
)

// defaultTTL 是一轮不提交就过期的时长。够长到"今天没空、明天接着填"，
// 短到不会积压一堆僵尸施测。
const defaultTTL = 7 * 24 * time.Hour

// Service 是施测的应用层。
//
// 三条产品约束写在方法里而不是文档里：
//   - 提交后不可改：改了就等于改了测量结果；
//   - 缺题不许提交：少答几题反而"更健康"是这类模块最典型的错误；
//   - 安全条目只产生一个后果——把这一轮标成 hold，不自动推荐、不自动外呼。
type Service struct {
	store   *storage.Assessments
	catalog *Catalog
}

// NewService 装配应用层。
func NewService(store *storage.Assessments, catalog *Catalog) *Service {
	return &Service{store: store, catalog: catalog}
}

// RunView 是一次施测的完整视图：定义 + 状态 + 作答。
// 报告与页面都从这一个结构渲染，避免两处拼装。
type RunView struct {
	Run        domain.AssessmentRun
	Instrument *domain.Instrument
	Answers    []domain.AssessmentAnswer
}

// MaxTotal 是这一版量表的满分。
func (v RunView) MaxTotal() *int {
	if v.Instrument == nil {
		return nil
	}
	n := v.Instrument.MaxTotal()
	return &n
}

// BandLabel 把档位编码翻成"中度"这样的两个字，不下发结论句。
func (v RunView) BandLabel() string {
	if v.Run.BandCode == "" || v.Instrument == nil {
		return ""
	}
	if band, ok := v.Instrument.Band(v.Run.BandCode); ok {
		return band.Label
	}
	return ""
}

// BandRange 是"10-14"这样的分值区间。
func (v RunView) BandRange() string {
	if v.Run.BandCode == "" || v.Instrument == nil {
		return ""
	}
	return v.Instrument.BandRange(v.Run.BandCode)
}

// BandEvidence 是档位的出处：页面上出现"中度"，旁边就该能指回哪篇文献。
func (v RunView) BandEvidence() string {
	if v.Run.BandCode == "" || v.Instrument == nil {
		return ""
	}
	if band, ok := v.Instrument.Band(v.Run.BandCode); ok {
		return band.Evidence
	}
	return ""
}

// Open 开一轮。用途只影响"前后测怎么配对"，不影响计分。
func (s *Service) Open(ownerID, accountID, code, purpose string) (RunView, error) {
	purpose = strings.TrimSpace(purpose)
	if purpose == "" {
		purpose = domain.PurposeStandalone
	}
	switch purpose {
	case domain.PurposePre, domain.PurposePost, domain.PurposeStandalone:
	default:
		return RunView{}, domain.Invalid("用途只能是 pre / post / standalone：" + purpose)
	}

	in, err := s.catalog.Require(code)
	if err != nil {
		return RunView{}, err
	}
	now := time.Now().UTC()
	expires := now.Add(defaultTTL)
	run := domain.AssessmentRun{
		ID: "ar-" + randHex(10), InstrumentCode: in.Code, InstrumentVersion: in.Version,
		OwnerID: ownerID, AccountID: strings.TrimSpace(accountID), Purpose: purpose,
		Status: domain.RunOpen, StartedAt: now, ExpiresAt: &expires,
	}
	if err := s.store.CreateRun(run); err != nil {
		return RunView{}, err
	}
	return RunView{Run: run, Instrument: &in, Answers: []domain.AssessmentAnswer{}}, nil
}

// Answer 提交一道题的作答。同一 linkId 重复提交即覆盖——用户回头改答案是常态。
//
// 对话式施测额外要求：原话必填，且 EvidenceSpan 必须是原话的子串。
// 这条校验是"模型把这句话归到第三档"唯一可被人工复核的凭据。
func (s *Service) Answer(runID, ownerID, accountID, linkID string,
	ordinal int, rawAnswer, evidenceSpan, source string) (RunView, error) {

	run, err := s.requireOwned(runID, ownerID, accountID)
	if err != nil {
		return RunView{}, err
	}
	in, err := s.instrumentOf(run)
	if err != nil {
		return RunView{}, err
	}
	if err := requireEditable(run); err != nil {
		return RunView{}, err
	}

	item, ok := in.Item(strings.TrimSpace(linkID))
	if !ok {
		return RunView{}, domain.Invalid("没有这道题：" + linkID)
	}
	if !domain.ValidOrdinal(in, ordinal) {
		return RunView{}, domain.Invalid("选项不在允许范围内：" + strconv.Itoa(ordinal))
	}

	src := domain.SourceManual
	evidence := ""
	if strings.TrimSpace(source) == domain.SourceConversation {
		src = domain.SourceConversation
		if strings.TrimSpace(rawAnswer) == "" {
			return RunView{}, domain.Invalid("对话式作答必须带上用户原话")
		}
		evidence = strings.TrimSpace(evidenceSpan)
		if evidence == "" {
			return RunView{}, domain.Invalid("对话式作答必须给出依据片段（用户原话的一部分）")
		}
		if !strings.Contains(rawAnswer, evidence) {
			return RunView{}, domain.Invalid("依据片段必须出自用户原话，不能是改写后的句子")
		}
	}

	if err := s.store.SaveAnswer(domain.AssessmentAnswer{
		RunID: run.ID, LinkID: item.LinkID, ItemCode: item.ItemCode, Ordinal: ordinal,
		RawAnswer: strings.TrimSpace(rawAnswer), EvidenceSpan: evidence, Source: src,
		AnsweredAt: time.Now().UTC(),
	}); err != nil {
		return RunView{}, err
	}

	if run.Status == domain.RunOpen {
		run.Status = domain.RunPartial
		if err := s.store.UpdateRun(run); err != nil {
			return RunView{}, err
		}
	}
	answers, err := s.store.Answers(run.ID)
	if err != nil {
		return RunView{}, err
	}
	return RunView{Run: run, Instrument: &in, Answers: answers}, nil
}

// Submit 提交并计分。缺任何一条必答题都拒绝——"少答几题反而更健康"是事故，不是容错。
func (s *Service) Submit(runID, ownerID, accountID string) (RunView, error) {
	run, err := s.requireOwned(runID, ownerID, accountID)
	if err != nil {
		return RunView{}, err
	}
	in, err := s.instrumentOf(run)
	if err != nil {
		return RunView{}, err
	}
	if run.Submitted() {
		return RunView{}, domain.Conflict("这一轮已经提交过了")
	}
	if err := requireEditable(run); err != nil {
		return RunView{}, err
	}

	answers, err := s.store.Answers(run.ID)
	if err != nil {
		return RunView{}, err
	}
	byLink := make(map[string]int, len(answers))
	for _, a := range answers {
		byLink[a.LinkID] = a.Ordinal
	}

	result := domain.Score(in, byLink)
	if !result.Complete() {
		return RunView{}, domain.Invalid("还有 " + strconv.Itoa(len(result.Missing)) +
			" 题没有作答：" + strings.Join(result.Missing, ", "))
	}
	if !result.HasBand {
		// 校验器保证最后一档覆盖满分，走到这里说明配置被手改过。
		return RunView{}, domain.Invalid("分数 " + strconv.Itoa(result.Total) + " 落在所有档位之外，量表配置有问题")
	}

	now := time.Now().UTC()
	total := result.Total
	run.Status = domain.RunSubmitted
	run.TotalScore = &total
	run.BandCode = result.Band.Code
	run.SubmittedAt = &now
	if result.SafetyTriggered() {
		run.SafetyStatus = domain.RunSafetyHold
		run.SafetyItem = result.SafetyHit[0].ItemCode
	}
	if err := s.store.UpdateRun(run); err != nil {
		return RunView{}, err
	}
	return RunView{Run: run, Instrument: &in, Answers: answers}, nil
}

// Get 读回一轮。
func (s *Service) Get(runID, ownerID, accountID string) (RunView, error) {
	run, err := s.requireOwned(runID, ownerID, accountID)
	if err != nil {
		return RunView{}, err
	}
	in, err := s.instrumentOf(run)
	if err != nil {
		return RunView{}, err
	}
	answers, err := s.store.Answers(run.ID)
	if err != nil {
		return RunView{}, err
	}
	return RunView{Run: run, Instrument: &in, Answers: answers}, nil
}

// List 读某个归属名下的施测。
func (s *Service) List(ownerID string, limit int) ([]domain.AssessmentRun, error) {
	return s.store.RunsByOwner(ownerID, limit)
}

// Interpret 把一句自由描述映射到某一档，**只给建议**。
// 它不写库：用户看到"听起来接近「好几天」"之后，仍然要自己点那个选项。
func (s *Service) Interpret(runID, ownerID, accountID, linkID, text string) (domain.Interpretation, error) {
	run, err := s.requireOwned(runID, ownerID, accountID)
	if err != nil {
		return domain.Interpretation{}, err
	}
	in, err := s.instrumentOf(run)
	if err != nil {
		return domain.Interpretation{}, err
	}
	if err := requireEditable(run); err != nil {
		return domain.Interpretation{}, err
	}
	if _, ok := in.Item(strings.TrimSpace(linkID)); !ok {
		return domain.Interpretation{}, domain.Invalid("没有这道题：" + linkID)
	}
	out, ok := domain.Interpret(in, text)
	if !ok {
		return domain.Interpretation{}, domain.Invalid(
			"这句话里没有频率词。可以说“几乎每天”“好几天”“偶尔”或“完全没有”，也可以直接点上面的选项。")
	}
	return out, nil
}

// RecordMood 记一次"此刻的状态"。它不属于任何一次会话：
// 测量集中在量表模块之后，"什么时候想点"不该被"是否正在聊天"绑住。
func (s *Service) RecordMood(ownerID, accountID string, score int) error {
	if score < domain.MoodMin || score > domain.MoodMax {
		return domain.Invalid("情绪自评必须在 0–10 之间")
	}
	return s.store.SaveMoodCheck(domain.MoodCheck{
		OwnerID: ownerID, AccountID: strings.TrimSpace(accountID), Score: score, At: time.Now().UTC(),
	})
}

// ---- 内部 ----

func (s *Service) instrumentOf(run domain.AssessmentRun) (domain.Instrument, error) {
	in, err := s.store.Instrument(run.InstrumentCode, run.InstrumentVersion)
	if err != nil {
		// 快照读不出来时按"不存在"处理：报告宁可打不开，
		// 也不能用另一版定义重算历史分数。
		return domain.Instrument{}, domain.Invalid("这一轮对应的量表版本已不可读")
	}
	return in, nil
}

func requireEditable(run domain.AssessmentRun) error {
	if run.Editable(time.Now().UTC()) {
		return nil
	}
	if run.Submitted() {
		return domain.Conflict("这一轮已经提交过了")
	}
	return domain.Invalid("这次施测已过期，请重新开始")
}

// requireOwned 与对话域同一条规则：账号令牌只认账号归属，设备令牌只认设备归属，两条不叠加。
func (s *Service) requireOwned(runID, ownerID, accountID string) (domain.AssessmentRun, error) {
	run, err := s.store.FindRun(runID)
	if err != nil {
		return run, domain.NotFound("施测不存在")
	}
	visible := false
	if strings.TrimSpace(accountID) != "" {
		visible = run.AccountID == accountID
	} else {
		visible = ownerID != "" && run.OwnerID == ownerID
	}
	if !visible {
		return run, domain.NotFound("施测不存在")
	}
	return run, nil
}

// randHex 生成不可枚举的短 id：量表轮次不该用自增序号，
// 否则"猜别人的 id"变成一件容易的事。
func randHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic("随机数生成失败：" + err.Error())
	}
	return hex.EncodeToString(buf)
}
