package com.socraticmind.app.assessment;

import com.socraticmind.common.assessment.Instrument;
import org.springframework.stereotype.Component;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * 把一句自由描述映射到量表的某一档——**用规则，不用模型**。
 *
 * <p>规则从量表配置里来（{@code answerOptions[].cues}），不写死在代码里：
 * 换一份量表、或换一种锚点（频次 → 困难程度），要改的是配置，不是这个类。
 * 配置没写 cues 时退回到内置的中文频次词表，只为兼容最早的 PHQ-9 定义。
 *
 * <p>三条边界：
 * <ol>
 *   <li>只做**建议**：调用方必须让用户自己点确认，不能拿它直接提交；</li>
 *   <li>命中多个不同档位时 {@code confident=false}，并反问一句，而不是取最大值蒙一个；</li>
 *   <li>只在用户已经说出锚点词时给结论；"最近很累"这类描述不猜——那是情绪，不是频次。</li>
 * </ol>
 */
@Component
public class AnswerInterpreter {

    /** 配置里没写 cues 时的兜底：中文频次词，按 PHQ-9 的四档锚点。 */
    private static final Map<Integer, Pattern> FALLBACK = Map.of(
            3, Pattern.compile("每天|天天|几乎每[一天天]|每一天|整[夜天]|一直|总是|无时无刻|天天都"),
            2, Pattern.compile("一半|大半|多数|经常|常常|很多时[候天]|好多天|不少天|超过一半|大部分时[候间]"),
            1, Pattern.compile("几天|有时候|偶尔|有时|几次|两三[天次]|有一阵|时不时|个别时[候天]"),
            0, Pattern.compile("没有|从没|从不|不会|根本不|完全没|一点也|压根|压根儿没"));

    /** 中文里"不"常作为程度词的一部分，这些不算否定。 */
    private static final String NOT_NEGATION =
            "差不多|不少|不停|不断|不仅|不但|不光|不止|不得不|不由得";

    private static final Pattern NEGATION = Pattern.compile("不|没|无|并非|而非");
    private static final int NEGATION_WINDOW = 6;

    /**
     * @param ordinal   建议的档位（0 起）
     * @param label     该档的文案，供页面直接显示
     * @param span      命中的原话片段，必须能在原句里原样找到
     * @param confident 是否只有一个档位被命中
     * @param ask       不确定时的反问；确定时为空
     */
    public record Interpretation(int ordinal, String label, String span, boolean confident, String ask) {
    }

    public Optional<Interpretation> interpret(Instrument instrument, String text) {
        if (text == null || text.isBlank()) return Optional.empty();
        String normalized = text.strip();
        if (normalized.length() > 200) normalized = normalized.substring(0, 200);

        List<Hit> hits = new ArrayList<>();
        for (Instrument.AnswerOption option : instrument.answerOptions()) {
            String span = firstCue(normalized, option);
            if (span != null) hits.add(new Hit(option.ordinal(), span));
        }
        if (hits.isEmpty()) return Optional.empty();

        Hit best = hits.stream().max((a, b) -> Integer.compare(a.ordinal(), b.ordinal())).orElseThrow();
        boolean confident = hits.stream().map(Hit::ordinal).distinct().count() == 1;

        String label = instrument.answerOptions().stream()
                .filter(o -> o.ordinal() == best.ordinal())
                .map(Instrument.AnswerOption::label)
                .findFirst()
                .orElse("第 " + (best.ordinal() + 1) + " 档");

        String ask = confident ? null
                : "这句话里出现了两种说法（比如“偶尔”和“几乎每天”）。你更倾向哪一种？直接点上面的选项更准。";

        return Optional.of(new Interpretation(best.ordinal(), label, best.span(), confident, ask));
    }

    /**
     * 在选项自己的 cues 里找命中的片段；没有 cues 时用内置词表。
     *
     * <p>同一档内返回**第一个未被否定**的命中。否定判断必须先于匹配：
     * "不是每天，只是偶尔"里，前半句不能算"每天"。
     */
    private static String firstCue(String text, Instrument.AnswerOption option) {
        List<String> cues = new ArrayList<>();
        if (!option.cues().isEmpty()) {
            cues.addAll(option.cues());
        } else if (!option.label().isBlank()) {
            cues.add(option.label());
        }
        if (cues.isEmpty()) {
            Pattern fallback = FALLBACK.get(option.ordinal());
            if (fallback == null) return null;
            return firstMatch(text, fallback);
        }

        for (String cue : cues) {
            if (cue == null || cue.isBlank()) continue;
            Pattern pattern = Pattern.compile(Pattern.quote(cue.trim()));
            Matcher matcher = pattern.matcher(text);
            while (matcher.find()) {
                if (!negated(text, matcher.start())) return matcher.group();
            }
        }
        Pattern fallback = FALLBACK.get(option.ordinal());
        String fromFallback = fallback == null ? null : firstMatch(text, fallback);
        return fromFallback;
    }

    private static String firstMatch(String text, Pattern pattern) {
        Matcher matcher = pattern.matcher(text);
        while (matcher.find()) {
            if (!negated(text, matcher.start())) return matcher.group();
        }
        return null;
    }

    private record Hit(int ordinal, String span) {
    }

    private static boolean negated(String text, int start) {
        int from = Math.max(0, start - NEGATION_WINDOW);
        String window = text.substring(from, start);
        // 先把"差不多 / 不少 / 不停 / 不仅"这类词里的"不"摘掉：
        // 它们是程度词，不是否定词。不摘的话，"差不多每天"会被判成"不是每天"，
        // 而这是这类规则最典型的误判——用户明明说的是天天。
        String cleaned = window.replaceAll(NOT_NEGATION, "");
        return NEGATION.matcher(cleaned).find();
    }
}
