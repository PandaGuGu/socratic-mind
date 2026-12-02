package com.socraticmind.app.assessment;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.socraticmind.common.assessment.Instrument;
import com.socraticmind.common.assessment.InstrumentValidator;
import org.junit.jupiter.api.Test;

import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 校验器的五条硬约束，外加"仓库里那份真实配置必须能过"。
 *
 * <p>最后一条不是形式主义：配置文件是最容易被手改的东西，
 * 而它错了不会有任何用户可见的报错——只会让每个人的档位偏一档。
 */
class InstrumentValidationTest {

    private final Instrument valid = AssessmentTestSupport.phq9();

    @Test
    void 合法定义没有错误() {
        assertEquals(List.of(), InstrumentValidator.validate(valid));
    }

    @Test
    void 安全题必须必答() {
        Instrument broken = withItems(valid, mapItems(valid, item ->
                item.linkId().equals("q9")
                        ? new Instrument.Item(item.linkId(), item.itemCode(), item.text(),
                        false, item.scored(), item.reverse(), "hold")
                        : item));

        assertTrue(errors(broken).stream().anyMatch(e -> e.contains("必须 required")),
                "允许跳过安全题等于允许漏判：" + errors(broken));
    }

    @Test
    void 分档必须带出处() {
        List<Instrument.Band> bands = new ArrayList<>(valid.bands());
        Instrument.Band last = bands.get(bands.size() - 1);
        bands.set(bands.size() - 1, new Instrument.Band(last.code(), last.label(), last.max(), " "));
        Instrument broken = withBands(valid, bands);

        assertTrue(errors(broken).stream().anyMatch(e -> e.contains("缺少出处")), errors(broken).toString());
    }

    @Test
    void 最后一档必须覆盖满分() {
        List<Instrument.Band> bands = new ArrayList<>(valid.bands());
        bands.set(bands.size() - 1, new Instrument.Band("severe", "重度", 26, "Kroenke 2001"));
        Instrument broken = withBands(valid, bands);

        assertTrue(errors(broken).stream().anyMatch(e -> e.contains("理论最高分")), errors(broken).toString());
    }

    @Test
    void 条目必须带编码() {
        Instrument broken = withItems(valid, mapItems(valid, item ->
                item.linkId().equals("q3")
                        ? new Instrument.Item(item.linkId(), null, item.text(),
                        item.required(), item.scored(), item.reverse(), item.safety())
                        : item));

        assertTrue(errors(broken).stream().anyMatch(e -> e.contains("缺少条目编码")), errors(broken).toString());
    }

    @Test
    void 选项序数必须连续() {
        Instrument broken = new Instrument(valid.code(), valid.version(), valid.locale(), valid.title(),
                valid.source(),
                List.of(new Instrument.AnswerOption("A", "一", 0),
                        new Instrument.AnswerOption("B", "二", 2)),
                valid.items(), valid.scoring(), valid.bands());

        assertTrue(errors(broken).stream().anyMatch(e -> e.contains("连续递增")), errors(broken).toString());
    }

    @Test
    void 仓库里的PHQ9配置能通过校验且数值正确() throws Exception {
        Path file = AssessmentTestSupport.configDir().resolve("phq9-1.json");
        assertTrue(Files.exists(file), "缺少配置文件：" + file);

        Instrument instrument = new ObjectMapper().readValue(file.toFile(), Instrument.class);

        assertEquals(List.of(), InstrumentValidator.validate(instrument), "仓库配置校验不通过");
        assertEquals(9, instrument.items().size());
        assertEquals(27, instrument.maxTotal());
        assertEquals("44261-6", instrument.scoring().totalCode());

        List<Integer> maxes = instrument.bands().stream().map(Instrument.Band::max).toList();
        assertEquals(List.of(4, 9, 14, 19, 27), maxes, "分档阈值必须是 Kroenke 2001 的 5/10/15/20");

        Instrument.Item safety = instrument.safetyItems().get(0);
        assertEquals("q9", safety.linkId());
        assertEquals("44260-8", safety.itemCode(), "第 9 题要能指回 LOINC 自伤条目");
        assertFalse(instrument.source().isBlank());

        // 档位要能回答"多少分算中度"：区间由相邻上限推出来。
        assertEquals("0-4", instrument.bandRange("minimal"));
        assertEquals("10-14", instrument.bandRange("moderate"));
        assertEquals("20-27", instrument.bandRange("severe"));
    }

    private List<String> errors(Instrument instrument) {
        return InstrumentValidator.validate(instrument);
    }

    private static Instrument withItems(Instrument base, List<Instrument.Item> items) {
        return new Instrument(base.code(), base.version(), base.locale(), base.title(), base.source(),
                base.answerOptions(), items, base.scoring(), base.bands());
    }

    private static Instrument withBands(Instrument base, List<Instrument.Band> bands) {
        return new Instrument(base.code(), base.version(), base.locale(), base.title(), base.source(),
                base.answerOptions(), base.items(), base.scoring(), bands);
    }

    private static List<Instrument.Item> mapItems(Instrument base,
                                                  java.util.function.UnaryOperator<Instrument.Item> mapper) {
        return base.items().stream().map(mapper).toList();
    }
}
