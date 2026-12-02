package com.socraticmind.infrastructure.mybatis.row;

import java.time.Instant;

/** cbt_message 的一行。按 seq 排序，读出来再交给领域对象重建历史。 */
public class CbtMessageRow {

    public String sessionId;
    public int seq;
    public String role;
    public String stage;
    public String content;
    public Instant at;
}
