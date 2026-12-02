package com.socraticmind.infrastructure.mybatis.row;

import java.time.Instant;

/** cbt_turn 的一行：只给审计看，不参与流程推进。 */
public class CbtTurnRow {

    public String sessionId;
    public int turnNo;
    public String action;
    public String stageFrom;
    public String stageTo;
    public String status;
    public String safetyRule;
    public String modelMode;
    public String guardRule;
    public long latencyMs;
    public Instant at;
}
