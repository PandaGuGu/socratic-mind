package com.socraticmind.common.assessment;

import java.time.Instant;

/**
 * 一道题的作答。
 *
 * <p>逐题存而不是只存总分，是为了三件事：
 * <ol>
 *   <li>复算——分数必须能从作答重新算出来，否则阈值一改就说不清旧报告怎么来的；</li>
 *   <li>指认——报告要能列出"哪一题答了什么"，而不是一个孤零零的数字；</li>
 *   <li>举证——安全条目的答案本身就是一次风险披露，它比"系统判定为高风险"更可核查。</li>
 * </ol>
 *
 * <p>{@code rawAnswer} 与 {@code evidenceSpan} 只在对话式施测时有值：
 * 前者是用户原话，后者是被判定为对应档位的那一小段。要求后者必须是前者的子串
 * （由服务层校验），这样"模型把这句话归到第三档"这件事可以被人工复核，而不是只有模型自己知道。
 */
public record AssessmentAnswer(String runId,
                               String linkId,
                               String itemCode,
                               int ordinal,
                               String rawAnswer,
                               String evidenceSpan,
                               String source,
                               Instant answeredAt) {

    public static final String SOURCE_MANUAL = "manual";
    public static final String SOURCE_CONVERSATION = "conversation";
}
