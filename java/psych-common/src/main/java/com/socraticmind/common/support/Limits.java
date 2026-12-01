package com.socraticmind.common.support;

/**
 * 两处以上用到的"死数"，放一处。
 *
 * 它们不是业务策略（策略在 RuntimeLimits / flow 配置里可调），而是实现层面的硬边界：
 * 再大也不接受、再小也得能跑。分开写两份的后果不是"多写一行"，是两边慢慢不一致。
 */
public final class Limits {

    /**
     * 请求体的绝对上限：即使运维把动态上限调到最大，也不接受超过这个长度的正文。
     * 房间与门外共用（以前两个控制器各写一份 20000）。
     */
    public static final int ABSOLUTE_MESSAGE_CEILING = 20_000;

    /**
     * 会话分段锁的条数。64 段够用且不占内存；调到 1024 也只是多几千字节。
     * 两个流程（CBT / 门外）必须用同一套分法，否则"同一会话的两次并发"可能落在两把锁上。
     */
    public static final int LOCK_STRIPES = 64;

    private Limits() {
    }
}
