package com.socraticmind.common.alert;

/**
 * 告警通道端口。
 *
 * 默认实现是通用 webhook（企业微信/钉钉/自建告警网关都能接），
 * 换成短信或电话外呼只需要再实现一遍这个接口——业务层不认通道。
 *
 * 三个审计字段是刻意放在端口上的：通道自己最清楚"发到哪儿"，
 * 让调用方去猜一个 targetKey，早晚会出现"库里记的地址和实际发的不一致"。
 */
public interface AlertNotifier {

    /** 通道名，落库用；同一通道的多次投递靠它聚合。 */
    String channel();

    /** 没配置地址时返回 false：调用方据此记 SKIPPED，而不是假装成功。 */
    boolean available();

    /** 收件地址的不可逆摘要，用于幂等。未配置时返回固定值。 */
    String targetKey();

    /** 给人看的脱敏目标，例如 "hooks.example.com"。 */
    String targetMasked();

    AlertSendResult send(AlertNotice notice);
}
