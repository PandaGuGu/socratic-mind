package com.socraticmind.common.alert;

import java.time.Instant;

/**
 * 一次投递尝试的最终状态。
 *
 * 一个 (alert, channel, target, trigger) 只留一行：重试更新这一行而不是再插一行，
 * 否则值班的人看到的会是"同一件事通知了五次"，而真相是"前四次没送到"。
 * 尝试次数与最后一次错误都在行上，历史细节留在日志里。
 *
 * targetKey 是收件地址的不可逆摘要，只用于幂等；targetMasked 才是给人看的那一行。
 * 库里不留明文号码的第二份拷贝。
 */
public record AlertDelivery(
        String id,
        String alertId,
        String channel,
        String targetKey,
        String targetMasked,
        String trigger,
        String status,
        int attempts,
        String lastError,
        Instant createdAt,
        Instant updatedAt
) {

    /** 用户勾选授权后由系统自动触发。 */
    public static final String AUTO = "AUTO";
    /** 当事人在危机卡片上按下"现在通知他"。 */
    public static final String USER = "USER";

    public static final String SENT = "SENT";
    public static final String FAILED = "FAILED";
    /** 通道没配置：不假装发送，也不留空。 */
    public static final String SKIPPED = "SKIPPED";
    /** 先落一行再发：发送进程崩了也能看出"有一次尝试没走完"。 */
    public static final String PENDING = "PENDING";

    public static AlertDelivery pending(String id, String alertId, String channel,
                                        String targetKey, String targetMasked, String trigger, Instant at) {
        return new AlertDelivery(id, alertId, channel, targetKey, targetMasked, trigger,
                PENDING, 0, null, at, at);
    }

    public AlertDelivery attempted(String result, String error, Instant at) {
        return new AlertDelivery(id, alertId, channel, targetKey, targetMasked, trigger,
                result, attempts + 1, truncate(error), createdAt, at);
    }

    public boolean sent() {
        return SENT.equals(status);
    }

    private static String truncate(String error) {
        if (error == null) return null;
        return error.length() <= 300 ? error : error.substring(0, 300);
    }
}
