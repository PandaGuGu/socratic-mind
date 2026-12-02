package com.socraticmind.infrastructure.mybatis.row;

import java.time.Instant;

/**
 * cbt_session 的一行。
 *
 * 这是**持久化行对象**，不是领域对象：字段与列一一对应，JSON 列保持字符串原样，
 * 由 {@code MyBatisCbtSessionStore} 负责与 {@code CbtSession} 互转。
 *
 * 为什么不让 MyBatis 直接映射到 CbtSession：
 * 领域对象的集合是 final 的、只暴露 {@code emotions()} 这类读方法，没有 setter；
 * 而"读库时调用 addMessage/addEvent"会把 updatedAt 刷成现在（历史上踩过，
 * 列表时间永远显示"刚刚"）。行对象与领域对象分开，转换的每一步都在一个地方看得见。
 *
 * 字段用 public：MyBatis 的 Reflector 对无 setter 的字段直接走 SetFieldInvoker，
 * 省掉 30 组 getter/setter；它们不该被业务代码引用——本包之外只有 store 会读。
 */
public class CbtSessionRow {

    public String id;
    public String threadId;
    public String userId;
    public String accountId;
    public String stage;
    public boolean awaitingUser;
    public String safetyStatus;
    public String safetyReason;
    public String targetProblem;
    public String situation;
    public String automaticThought;
    public String emotions;
    public String evidenceFor;
    public String evidenceAgainst;
    public String candidateThought;
    public String userConfirmedThought;
    public String interventionType;
    public String actionPlan;
    public String actionResult;
    public String summary;
    public String pendingQuestion;
    public String moodPoints;
    public String distortions;
    public String contactName;
    public String contactPhone;
    public String contactRelation;
    public Instant contactConsentAt;
    public Instant safetyAckAt;
    public String safetyAckBy;
    public Instant createdAt;
    public Instant updatedAt;
}
