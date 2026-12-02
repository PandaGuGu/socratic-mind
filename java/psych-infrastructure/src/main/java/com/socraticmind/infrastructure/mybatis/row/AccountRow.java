package com.socraticmind.infrastructure.mybatis.row;

import java.time.Instant;

/** app_account 的一行。"能证明你是你"的最小集合，不含会话归属。 */
public class AccountRow {

    public String id;
    public String email;
    public String passwordHash;
    public String displayName;
    public Instant createdAt;
    public Instant lastLoginAt;
    public int tokenEpoch;
    public String recoveryHash;
    public Instant recoveryUsedAt;
    public String contactName;
    public String contactPhone;
    public String contactRelation;
    public Instant contactConsentAt;
}
