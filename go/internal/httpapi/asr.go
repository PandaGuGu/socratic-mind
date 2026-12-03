package httpapi

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/socraticmind/psychd/internal/asr"
)

// maxAudioBytes 与 Java 版一致：8 MB 的 16k 单声道 WAV 约 4 分钟，足够一段倾诉。
const maxAudioBytes = 8 << 20

func (s *Server) asrService() *asr.Service {
	if e := s.ext(); e != nil {
		return e.Asr
	}
	return nil
}

// asrStatus 告诉页面"本机转写有没有配"。
// 字段名与 Java 版一致（available）：页面据此决定要不要显示录音按钮。
func (s *Server) asrStatus(w http.ResponseWriter, r *http.Request) {
	svc := s.asrService()
	writeJSON(w, http.StatusOK, map[string]any{"available": svc != nil && svc.Available()})
}

// transcribe 收一段 WAV，交本机命令转成文字。
//
// 音频不落库、不进日志：写临时文件，转完即删。没配转写命令时回 503，
// 页面据此提示"直接打字"，而不是静默失败——"看起来在转、其实没转"是最坏的一种体验。
func (s *Server) transcribe(w http.ResponseWriter, r *http.Request) {
	svc := s.asrService()
	if svc == nil || !svc.Available() {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Code: "ASR_UNAVAILABLE", Message: "这个环境没有配置本地语音转写，请直接用文字输入"})
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxAudioBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Code: "INVALID_AUDIO", Message: "读不到音频"})
		return
	}
	if len(body) == 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Code: "EMPTY_AUDIO", Message: "没有收到音频"})
		return
	}
	if len(body) > maxAudioBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Code: "AUDIO_TOO_LARGE", Message: "录音太长了"})
		return
	}

	// 按 IP 限流：转写是本机进程，一个人连点会把 CPU 占满。
	lim := s.limitsOf()
	if !s.limiter.Allow("asr:"+ipOf(r), lim.AsrPerMinute, time.Minute) {
		writeError(w, errRateLimited)
		return
	}

	text, err := svc.Transcribe(body)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"text": text})
	case errors.Is(err, asr.ErrEmptyAudio):
		writeJSON(w, http.StatusBadRequest, apiError{Code: "INVALID_AUDIO", Message: err.Error()})
	case errors.Is(err, asr.ErrUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "ASR_UNAVAILABLE", Message: err.Error()})
	default:
		// 超时、进程非零退出、脚本报错都归到这里：原因要带回页面，别让用户以为是没说话。
		msg := err.Error()
		if errors.Is(err, asr.ErrTimeout) {
			msg = "转写超时，再说一次或直接打字"
		}
		writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "ASR_FAILED", Message: msg})
	}
}
