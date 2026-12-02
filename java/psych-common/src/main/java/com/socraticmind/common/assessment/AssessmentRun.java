package com.socraticmind.common.assessment;

import java.time.Instant;

/**
 * 一次施测。
 *
 * <p>它是状态机而不是一张结果表：{@code open} 期间可以逐题改答案（用户常常写完一句
 * 又回来改），{@code submitted} 之后一律只读——改了就等于改了测量结果，
 * 而报告要证明"这个分数对应这份作答"。
 *
 * <p>{@code ownerId} 与 {@code accountId} 的分工沿用会话域（ADR-0009）：
 * 前者是设备，后者是自愿叠加的账号。两条路不叠加，避免"换账号登录看到前一个人的记录"。
 *
 * <p>{@code totalScore} / {@code bandCode} 在提交那一刻写成死值，不再随配置变化——
 * 阈值以后调整，历史报告仍然显示当时的判定，这是"可复核"的前提。
 */
public record AssessmentRun(String id,
                            String instrumentCode,
                            String instrumentVersion,
                            String ownerId,
                            String accountId,
                            String purpose,
                            String status,
                            Integer totalScore,
                            String bandCode,
                            String safetyStatus,
                            String safetyItem,
                            Instant startedAt,
                            Instant submittedAt,
                            Instant expiresAt) {

    public static final String STATUS_OPEN = "open";
    public static final String STATUS_PARTIAL = "partial";
    public static final String STATUS_SUBMITTED = "submitted";
    public static final String STATUS_EXPIRED = "expired";
    public static final String STATUS_CANCELLED = "cancelled";

    /** 用途只有三种：前后测配对靠它，不靠"时间接近"去猜。 */
    public static final String PURPOSE_PRE = "pre";
    public static final String PURPOSE_POST = "post";
    public static final String PURPOSE_STANDALONE = "standalone";

    public static final String SAFETY_HOLD = "hold";

    public boolean submitted() {
        return STATUS_SUBMITTED.equals(status);
    }

    public boolean editable(Instant now) {
        if (submitted() || STATUS_CANCELLED.equals(status) || STATUS_EXPIRED.equals(status)) return false;
        return expiresAt == null || expiresAt.isAfter(now);
    }

    public boolean safetyTriggered() {
        return SAFETY_HOLD.equals(safetyStatus);
    }
}
