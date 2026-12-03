package domain

// NotFound 造一个"不存在"，并带上这一处该说的话。
//
// 统一用 404 是为了不把"这个 id 存在"变成可探测的信息；
// 但话说得对不对是另一件事——量表那边说"施测不存在"，比说"会话不存在"更接近事实。
type ErrNotFoundMsg struct{ Msg string }

func (e ErrNotFoundMsg) Error() string { return e.Msg }

// Is 让 errors.Is(err, ErrNotFound) 依然成立，上层的 404 映射不用改。
func (e ErrNotFoundMsg) Is(target error) bool { return target == ErrNotFound }

// NotFound 造一个带文案的 404。
func NotFound(msg string) error { return ErrNotFoundMsg{Msg: msg} }

// ErrInvalid 是"请求本身不合法"的载体：参数缺、选项越界、状态不允许的操作里
// 那些该回 422 的一类。带原文而不是让上层重新拼一句话，
// 是因为这些话多数是写给用户看的（"还有 3 题没有作答：q3, q4, q9"）。
type ErrInvalid struct{ Msg string }

func (e ErrInvalid) Error() string { return e.Msg }

// Invalid 造一个 422。
func Invalid(msg string) error { return ErrInvalid{Msg: msg} }

// ErrConflict 表示状态冲突（409）：已经提交过、重复确认、流程不允许这一步。
type ErrConflict struct{ Msg string }

func (e ErrConflict) Error() string { return e.Msg }

// Conflict 造一个 409。
func Conflict(msg string) error { return ErrConflict{Msg: msg} }
