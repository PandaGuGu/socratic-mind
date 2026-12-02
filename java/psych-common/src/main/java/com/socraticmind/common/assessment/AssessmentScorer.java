package com.socraticmind.common.assessment;

import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Set;

/**
 * 计分器：纯函数，不碰数据库、不调模型、不看身份。
 *
 * <p>它要能回答的只有三个问题：总分多少、落在哪一档、有没有安全条目被答出来。
 * 其余一概不管——不给建议、不给结论、不给"你是否需要帮助"。
 *
 * <p>与那份常见做法（把未作答的题 {@code continue} 掉再累加）的关键差别：
 * 缺任何一条必答题都算**不完整**，调用方必须拒绝提交。少答几题反而"更健康"，
 * 是这类模块最容易出的事故。
 */
public final class AssessmentScorer {

    private AssessmentScorer() {
    }

    /**
     * 一次计分的结果。
     *
     * <p>{@code total} 只在 {@link #complete()} 为真时有意义：缺题时它只是已答部分的合计，
     * 拿它去查分档会得出"比实际更轻"的结论，所以 {@code band} 此时为 null。
     */
    public record Result(int total, Instrument.Band band, List<Instrument.Item> safetyHits,
                         List<String> missingLinkIds) {

        public boolean complete() {
            return missingLinkIds.isEmpty();
        }

        public boolean safetyTriggered() {
            return !safetyHits.isEmpty();
        }
    }

    /**
     * @param answers linkId → 序数（0 起）。多余键忽略，缺失键进入缺题列表。
     */
    public static Result score(Instrument instrument, Map<String, Integer> answers) {
        Objects.requireNonNull(instrument, "instrument");
        Objects.requireNonNull(answers, "answers");

        int maxOrdinal = instrument.maxOrdinal();
        List<String> missing = new ArrayList<>();
        int total = 0;

        for (Instrument.Item item : instrument.items()) {
            Integer raw = answers.get(item.linkId());
            if (raw == null) {
                if (item.required()) missing.add(item.linkId());
                continue;
            }
            if (!item.scored()) continue;
            total += item.reverse() ? maxOrdinal - raw : raw;
        }

        // 安全条目按"原序数"判断，不按反向换算后的值：安全语义跟着题目走，
        // 不能被计分技巧翻转（否则一条反向计分的自伤题会在"答得越重分越低"时漏判）。
        List<Instrument.Item> hits = instrument.safetyItems().stream()
                .filter(item -> {
                    Integer raw = answers.get(item.linkId());
                    return raw != null && raw > 0;
                })
                .toList();

        Instrument.Band band = missing.isEmpty()
                ? instrument.bandFor(total).orElse(null)
                : null;

        return new Result(total, band, List.copyOf(hits), List.copyOf(missing));
    }

    /** 合法性校验：序数必须落在选项范围内，且不能是"未答"的替身。 */
    public static void requireValidOrdinal(Instrument instrument, int ordinal) {
        Set<Integer> allowed = new LinkedHashSet<>(instrument.answerOptions().stream()
                .map(Instrument.AnswerOption::ordinal).toList());
        if (!allowed.contains(ordinal)) {
            throw new IllegalArgumentException("选项不在允许范围内：" + ordinal);
        }
    }
}
