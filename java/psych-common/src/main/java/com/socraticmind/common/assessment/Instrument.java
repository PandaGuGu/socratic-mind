package com.socraticmind.common.assessment;

import java.util.List;
import java.util.Optional;

/**
 * 一份量表的定义：题目、选项、计分与分档。
 *
 * <p>它是**数据**，不是代码。理由有三条，缺一条这个设计就不成立：
 * <ol>
 *   <li>阈值会变：同一条目在不同文献修订版里可能换档，改阈值不该改 Java；</li>
 *   <li>量表会换：今天 PHQ-9，明天 GAD-7，代码只该认"条目 + 序数 + 分档"这三个概念；</li>
 *   <li>历史要能复算：采集到的作答永远钉在某个 {@code code + version} 上，
 *       配置文件后来被改被删，旧报告仍然打得开（快照存在库里）。</li>
 * </ol>
 *
 * <p>字段与 FHIR {@code Questionnaire} 的最小交集对齐：{@code linkId} 对应 item.linkId，
 * {@code itemCode} 存 LOINC 编码，选项上的 {@code ordinal} 对应
 * {@code ordinalValue} 扩展。之所以不直接上完整 FHIR，是因为本项目不需要
 * 表达式语言与嵌套分组——只借它的**编码方式**，让条目可以被外部系统指认。
 *
 * <p>刻意不加 {@code @JsonIgnoreProperties}：配置里写错一个键名就应该启动时报错，
 * 而不是静默丢掉一个字段，然后在某天发现少算了一道题。
 */
public record Instrument(String code,
                         String version,
                         String locale,
                         String title,
                         String source,
                         List<AnswerOption> answerOptions,
                         List<Item> items,
                         Scoring scoring,
                         List<Band> bands) {

    /**
     * 一个可选档位。{@code ordinal} 是计分用的序数，{@code code} 是 LOINC 答案编码。
     *
     * <p>{@code cues} 是"用户可能会怎么说"的同义词，供自由描述映射用。
     * 放在配置里而不是写进 Java：换一份量表（或换一种锚点：频次 → 困难程度）时，
     * 映射规则要跟着换，而那是内容问题，不是代码问题。
     */
    public record AnswerOption(String code, String label, int ordinal, List<String> cues) {

        public AnswerOption {
            cues = cues == null ? List.of() : List.copyOf(cues);
        }

        /** 兼容只有编码/文案/序数的旧配置。 */
        public AnswerOption(String code, String label, int ordinal) {
            this(code, label, ordinal, List.of());
        }
    }

    /**
     * 一道题。
     *
     * <p>{@code required} 与 {@code scored} 是两件事，不能合并：
     * 必答但不计分的题（如功能受损条目）存在；计分但不强制的题（附加模块）也存在。
     *
     * <p>{@code safety} 非空表示这道题答出任何非零档都要进安全流程。它必须同时
     * {@code required}——安全题不允许被跳过，否则"漏掉"就成了默认结果。
     */
    public record Item(String linkId,
                       String itemCode,
                       String text,
                       boolean required,
                       boolean scored,
                       boolean reverse,
                       String safety) {

        public static final String SAFETY_HOLD = "hold";

        public boolean safetyItem() {
            return safety != null && !safety.isBlank();
        }
    }

    /** 计分方式。目前只有求和；留着 type 是为了将来加子量表（如 PHQ-9 的躯体/认知两因子）。 */
    public record Scoring(String type, String totalCode) {

        public static final String SUM = "sum";
    }

    /**
     * 一档结果。
     *
     * <p>{@code evidence} 不是注释，是必填：分档数字必须能指回某篇文献的某张表。
     * 拿不出出处的阈值只能做"跟自己比"，那就退化成情绪刻度，不该出现在这里。
     */
    public record Band(String code, String label, int max, String evidence) {
    }

    public Instrument {
        answerOptions = answerOptions == null ? List.of() : List.copyOf(answerOptions);
        items = items == null ? List.of() : List.copyOf(items);
        bands = bands == null ? List.of() : List.copyOf(bands);
    }

    public List<Item> scoredItems() {
        return items.stream().filter(Item::scored).toList();
    }

    public List<Item> requiredItems() {
        return items.stream().filter(Item::required).toList();
    }

    public List<Item> safetyItems() {
        return items.stream().filter(Item::safetyItem).toList();
    }

    /** 序数上限。反向计分用 {@code max - ordinal} 换算，所以它同时是换算基准。 */
    public int maxOrdinal() {
        return answerOptions.stream().mapToInt(AnswerOption::ordinal).max().orElse(0);
    }

    /** 理论最高总分。反向计分不改变取值范围，所以按"计分题数 × 序数上限"算即可。 */
    public int maxTotal() {
        return scoredItems().size() * maxOrdinal();
    }

    public Optional<Item> item(String linkId) {
        if (linkId == null) return Optional.empty();
        return items.stream().filter(i -> linkId.equals(i.linkId())).findFirst();
    }

    public Optional<Band> bandFor(int total) {
        return bands.stream().filter(b -> total <= b.max()).findFirst();
    }

    public Optional<Band> band(String code) {
        if (code == null) return Optional.empty();
        return bands.stream().filter(b -> code.equals(b.code())).findFirst();
    }

    /**
     * 某一档的分值区间，如 {@code 10-14}。
     *
     * <p>报告上只写"中度"是不够的：读的人会问"多少分算中度"。
     * 区间由相邻两档的上限推出来，所以改阈值之后区间自动跟着变，不会与档位脱节。
     */
    public String bandRange(String code) {
        for (int i = 0; i < bands.size(); i++) {
            Band band = bands.get(i);
            if (!band.code().equals(code)) continue;
            int lower = i == 0 ? 0 : bands.get(i - 1).max() + 1;
            return lower == band.max() ? String.valueOf(lower) : lower + "-" + band.max();
        }
        return null;
    }
}
