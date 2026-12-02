package com.socraticmind.common.alert;

import java.time.Instant;

/**
 * 发出去的一条通知。只有"该让对方知道的最小事实"，没有聊天原文。
 *
 * 为什么连摘要都不带：通知会落在第三方通道（webhook、短信网关）与对方手机上，
 * 一旦发出去就收不回来。会话 id 只够值班的人在后台定位到那一段，
 * 具体说了什么必须由有权限的人在系统内查看。
 */
public record AlertNotice(
        /** crisis.alert（给值班的人）/ contact.notify（给用户自己留的联系人） */
        String event,
        String alertId,
        String sessionId,
        String kind,
        String rule,
        Instant at,
        String contactName,
        String contactRelation,
        String contactPhone,
        String message
) {

    public static final String CRISIS_ALERT = "crisis.alert";
    public static final String CONTACT_NOTIFY = "contact.notify";

    public boolean toContact() {
        return CONTACT_NOTIFY.equals(event);
    }
}
