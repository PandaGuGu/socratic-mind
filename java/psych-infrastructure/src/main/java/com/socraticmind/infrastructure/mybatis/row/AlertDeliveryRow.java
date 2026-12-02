package com.socraticmind.infrastructure.mybatis.row;

import java.time.Instant;

/** crisis_alert_delivery 的一行。重试更新同一行，不追加新行。 */
public class AlertDeliveryRow {

    public String id;
    public String alertId;
    public String channel;
    public String targetKey;
    public String targetMasked;
    public String triggerKind;
    public String status;
    public int attempts;
    public String lastError;
    public Instant createdAt;
    public Instant updatedAt;
}
