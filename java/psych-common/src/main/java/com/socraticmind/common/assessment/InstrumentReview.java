package com.socraticmind.common.assessment;

import java.time.Instant;

/**
 * 一份量表版本的审核签字。
 *
 * <p>签的是什么，必须写清楚：不是"这个量表适合谁"，而是三条可核查事实——
 * 题干与官方中文版逐字一致、计分规则与原文一致、每一档阈值能指回文献。
 * 本项目没有临床团队，所以这里只能叫"文献核对"，界面与文档都不许写成临床审核。
 *
 * <p>与资料审核（{@code kb_document_review}）走同一条流水线，但单独一张表：
 * 那张表的 {@code acl_snapshot} 表达"这份文档给谁看"，量表没有可见范围这回事，
 * 硬塞会逼着每行写一个空字段，并让后来的人以为它真的有过 ACL。
 */
public record InstrumentReview(String code,
                               String version,
                               String decision,
                               String operatorName,
                               String note,
                               Instant reviewedAt) {

    public static final String APPROVE = "approve";
    public static final String REJECT = "reject";

    public boolean approved() {
        return APPROVE.equals(decision);
    }
}
