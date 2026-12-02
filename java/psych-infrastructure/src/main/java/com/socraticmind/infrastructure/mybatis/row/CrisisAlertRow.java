package com.socraticmind.infrastructure.mybatis.row;

import java.time.Instant;

/** crisis_alert 的一行。 */
public class CrisisAlertRow {

    public String id;
    public String sessionId;
    public String userId;
    public String accountId;
    public String kind;
    public String rule;
    public String reason;
    public String status;
    public String ackedBy;
    public Instant ackedAt;
    public Instant createdAt;
}
