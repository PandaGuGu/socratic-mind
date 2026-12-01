package com.socraticmind.session;

/**
 * 情绪自评的刻度。
 *
 * 0–10 是产品口径，"≤3 进关注"是后台标记的阈值（不是危机判定）。这三个数以前散在
 * DTO 的 {@code @Min/@Max}、控制器里的 {@code <= 3}、前端 11 个按钮、CSS 的
 * {@code i<=3}、趋势图的 {@code [0,5,10]} 里——改一处不会同步别处。
 *
 * 现在集中在这里，并由 {@code GET /api/content} 下发给页面；刻度若真要换，
 * 只有一处需要改（注解用的是编译期常量，所以这里必须是 static final int）。
 */
public final class MoodScale {

    public static final int MIN = 0;
    public static final int MAX = 10;
    /** 低于等于这个分数会进"关注"状态：只影响后台标记与下次提示，不改变流程、不触发暂停。 */
    public static final int WATCH_AT = 3;

    private MoodScale() {
    }

    public static boolean valid(int score) {
        return score >= MIN && score <= MAX;
    }
}
