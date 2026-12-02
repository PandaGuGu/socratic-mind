package com.socraticmind.session;

import java.time.Instant;
import java.time.ZoneId;
import java.time.format.DateTimeFormatter;
import java.util.List;

/**
 * 安全暂停时给用户看的"危机卡片"。
 *
 * 为什么默认不是"自动外呼"：我们没有资质，也不能替用户判断该不该惊动别人；
 * 误报的代价由用户承担。所以卡片做三件事——
 * 1. 把求助方式放在最前面：你所在地区的急救与心理援助，这是不依赖任何人的兜底；
 * 2. 把用户自己填的联系人原样回显，手机号不脱敏（这是他自己的数据）；
 * 3. 生成一段**用户自己发**的通知文案，复制即可发给对方。
 *
 * v0.9.2 补的那条路仍然由用户先开锁：只有他在卡片上勾过"危机时可以用这个号码通知他"，
 * 或者当场按下"现在通知他"，系统才会真的投递一条通知（不含聊天原文）。
 * 授权是 {@code contactConsentAt} 非空；没有它，卡片与以前完全一样——只回显、只生成文案。
 */
public record CrisisCard(
        List<String> hotlines,
        String contactName,
        String contactPhone,
        String contactRelation,
        String notice,
        Instant raisedAt,
        boolean acknowledged,
        /** 用户在本次会话里授权过"危机时通知他"。 */
        boolean notifyConsent,
        /** 有号码 = 技术上可投递；与授权合起来才决定谁能一键通知。 */
        boolean notifyReady
) {

    /**
     * 默认只给"去哪里找"，不给具体号码。
     *
     * 不同国家与地区的急救、心理援助号码不同：写死某一地区的号码，会让另一个地区的用户
     * 在真正的危机里拨错号。需要给出本地号码时，由部署方按服务地区替换这三行，
     * 或调用 {@link #of(CbtSession, String, List)} 传入自己的清单。
     */
    public static final List<String> DEFAULT_HOTLINES = List.of(
            "你所在地区的急救电话（紧急救助号码）",
            "你所在地区的心理援助热线（可在当地卫生部门或医院官网查询）");

    private static final DateTimeFormatter WHEN =
            DateTimeFormatter.ofPattern("M 月 d 日 HH:mm").withZone(ZoneId.systemDefault());

    public static CrisisCard of(CbtSession session, String reason) {
        return of(session, reason, DEFAULT_HOTLINES);
    }

    /** @param contacts 部署方按服务地区配置的求助方式；为空时退回默认的"所在地区"写法 */
    public static CrisisCard of(CbtSession session, String reason, List<String> contacts) {
        List<String> lines = (contacts == null || contacts.isEmpty()) ? DEFAULT_HOTLINES : contacts;
        boolean phone = session.contactPhone() != null && !session.contactPhone().isBlank();
        return new CrisisCard(List.copyOf(lines), session.contactName(), session.contactPhone(),
                session.contactRelation(), buildNotice(),
                Instant.now(), session.safetyAckAt() != null,
                session.contactConsentAt() != null, phone);
    }

    /**
     * 文案不写"你被判定为有风险"——那等于给用户一句他不想转发的话。
     * 也不写规则 id 与分数：卡片是给用户用的，不是给系统看的。
     */
    private static String buildNotice() {
        String when = WHEN.format(Instant.now());
        return "（这是我在一个心理自助练习里生成的一段话，发不发由我决定。）\n"
                + when + "，我在练习里说了一些让自己担心的话。"
                + "如果方便，能不能联系我一下？不用劝我，聊两句就行。";
    }
}
