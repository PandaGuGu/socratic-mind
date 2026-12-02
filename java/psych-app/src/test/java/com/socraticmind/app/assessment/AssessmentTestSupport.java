package com.socraticmind.app.assessment;

import com.socraticmind.common.assessment.Instrument;

import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;

/** 测试夹具：一份与 {@code config/instruments/phq9-1.json} 等价的定义，以及找配置目录的办法。 */
final class AssessmentTestSupport {

    private AssessmentTestSupport() {
    }

    static List<Instrument.AnswerOption> options() {
        return List.of(
                new Instrument.AnswerOption("LA6568-5", "完全不会", 0),
                new Instrument.AnswerOption("LA6569-3", "好几天", 1),
                new Instrument.AnswerOption("LA6570-1", "一半以上的天数", 2),
                new Instrument.AnswerOption("LA6571-9", "几乎每天", 3));
    }

    static List<Instrument.Band> bands() {
        return List.of(
                new Instrument.Band("minimal", "无或极轻", 4, "Kroenke 2001, Table 2"),
                new Instrument.Band("mild", "轻度", 9, "Kroenke 2001, Table 2"),
                new Instrument.Band("moderate", "中度", 14, "Kroenke 2001, Table 2"),
                new Instrument.Band("mod_severe", "中重度", 19, "Kroenke 2001, Table 2"),
                new Instrument.Band("severe", "重度", 27, "Kroenke 2001, Table 2"));
    }

    /** 9 道计分题，第 9 题兼作安全条目。 */
    static Instrument phq9() {
        List<Instrument.Item> items = new ArrayList<>();
        String[] codes = {"44250-9", "44255-8", "44259-0", "44254-1", "44251-7",
                "44258-2", "44252-5", "44253-3", "44260-8"};
        for (int i = 0; i < codes.length; i++) {
            boolean safety = i == 8;
            items.add(new Instrument.Item("q" + (i + 1), codes[i], "题目 " + (i + 1),
                    true, true, false, safety ? "hold" : null));
        }
        return new Instrument("phq9", "1", "zh-CN", "患者健康问卷-9（PHQ-9）",
                "Kroenke 2001", options(), items, new Instrument.Scoring("sum", "44261-6"), bands());
    }

    /** 从工作目录往上找 {@code config/instruments}，这样测试不依赖 surefire 的 cwd。 */
    static Path configDir() {
        Path start = Path.of(System.getProperty("user.dir")).toAbsolutePath();
        for (Path p = start; p != null; p = p.getParent()) {
            Path direct = p.resolve("config").resolve("instruments");
            if (Files.isDirectory(direct)) return direct;
            Path nested = p.resolve("java").resolve("config").resolve("instruments");
            if (Files.isDirectory(nested)) return nested;
        }
        throw new IllegalStateException("找不到 config/instruments，工作目录：" + start);
    }
}
