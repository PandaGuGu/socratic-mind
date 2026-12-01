package com.socraticmind.session;

/**
 * CBT 阶段。对外呈现压到 5 段（对应界面上那五颗石子），内部保留更细的节点，
 * 因为"用户确认"与"行动计划"是两件事，混在一段里就无法表达中断。
 */
public enum CbtStage {

    PROBLEM_IDENTIFICATION("情境", 0),
    COGNITIVE_EXTRACTION("想法", 1),
    COGNITIVE_REVIEW("检验", 2),
    INTERVENTION_DECISION("行动", 3),
    /** 可选分支：行为实验。由"行动"按干预类型路由进来，不改变可见段位。 */
    BEHAVIORAL_EXPERIMENT("行为实验", 3),
    /** 可选分支：现实问题解决。与行为实验互斥，二选一。 */
    PRACTICAL_PROBLEM_SOLVING("问题解决", 3),
    /** 可选判断节点：不算话术节点，路由完就继续，不等待用户输入。 */
    CONDITION("判断", 3),
    ACTION_CONFIRM("确认", 3),
    ACTION_REVIEW("复盘", 4),
    SESSION_SUMMARY("总结", 4),
    SAFETY_HOLD("暂停", -1),
    ENDED("结束", -1),
    /**
     * 门外：不走流程的自由对话。
     *
     * 它和上面几段的区别不是"多一个节点"，而是"不在流程里"——没有石子、没有待确认、
     * 没有推进条件。放进同一个枚举是为了复用会话存储与历史（窗外能一起回看），
     * 而不是为了让它出现在状态机里。
     */
    FREE("门外", -1);

    private final String label;
    private final int visibleIndex;

    CbtStage(String label, int visibleIndex) {
        this.label = label;
        this.visibleIndex = visibleIndex;
    }

    public String label() {
        return label;
    }

    /** 0~4；安全暂停与结束返回 -1（界面上不显示进度）。 */
    public int visibleIndex() {
        return visibleIndex;
    }

    public boolean isTerminal() {
        return this == ENDED || this == SAFETY_HOLD;
    }

    /**
     * 界面上那五颗石子：一段一颗，同一段里的分支、确认、总结不再占新石子。
     *
     * 前端以前把这五个名字抄在自己的数组里（`STAGES = ["情境", ...]`），
     * 改标签要改两处、加阶段会静默出错。这里把它变成唯一的一份，
     * 由 {@code GET /api/content} 下发给页面。
     */
    public static final java.util.List<CbtStage> STONES = java.util.List.of(
            PROBLEM_IDENTIFICATION, COGNITIVE_EXTRACTION, COGNITIVE_REVIEW,
            INTERVENTION_DECISION, ACTION_REVIEW);
}
