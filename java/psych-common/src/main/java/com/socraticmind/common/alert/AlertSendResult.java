package com.socraticmind.common.alert;

/**
 * 通道对一次发送的回答。
 *
 * 通道只回答"送到没送到"，不解释业务：成功、失败、没配置三种，
 * 对应 {@link AlertDelivery#SENT} / {@link AlertDelivery#FAILED} / {@link AlertDelivery#SKIPPED}。
 */
public record AlertSendResult(String status, String error) {

    public static AlertSendResult sent() {
        return new AlertSendResult(AlertDelivery.SENT, null);
    }

    public static AlertSendResult failed(String error) {
        return new AlertSendResult(AlertDelivery.FAILED, error);
    }

    public static AlertSendResult skipped(String reason) {
        return new AlertSendResult(AlertDelivery.SKIPPED, reason);
    }
}
