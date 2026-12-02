package com.socraticmind.common.assessment;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.regex.Pattern;

/**
 * 量表定义的结构校验：发布前跑，一条不通过就不许入库。
 *
 * <p>为什么校验比流程画布那次更严：流程错了用户能感觉到（走不下去），
 * 量表错了用户感觉不到——分数照样出，档位照样显示，只是它是错的。
 * 所以这里宁可把"版本号看着不像版本号"这种小事也拦下来。
 *
 * <p>四类硬约束：
 * <ol>
 *   <li><b>可指认</b>：每个条目要有编码（LOINC），每一档要有出处。
 *       没有编码的题无法与外部系统对齐，没有出处的阈值等于自创；</li>
 *   <li><b>可计分</b>：选项序数从 0 连续、分档阈值严格递增且覆盖到最高分；</li>
 *   <li><b>安全题不可跳</b>：{@code safety} 非空则必须 {@code required}；</li>
 *   <li><b>版本不可省</b>：没有版本的量表没法"钉住历史"。</li>
 * </ol>
 */
public final class InstrumentValidator {

    private static final Pattern CODE = Pattern.compile("[a-z0-9][a-z0-9-]{0,47}");
    private static final Pattern VERSION = Pattern.compile("[0-9]+(\\.[0-9]+)*");

    private InstrumentValidator() {
    }

    public static List<String> validate(Instrument instrument) {
        List<String> errors = new ArrayList<>();
        if (instrument == null) {
            return List.of("量表定义为空");
        }

        if (blank(instrument.code()) || !CODE.matcher(instrument.code()).matches()) {
            errors.add("code 必须是小写字母/数字/连字符，且不超过 48 字符：" + instrument.code());
        }
        if (blank(instrument.version()) || !VERSION.matcher(instrument.version()).matches()) {
            errors.add("version 必须是数字（可带点），例如 1 或 1.1：" + instrument.version());
        }
        if (blank(instrument.title())) {
            errors.add("title 不能为空");
        }
        if (blank(instrument.source())) {
            errors.add("source 不能为空：收录标准要求每个条目与阈值都能指回文献");
        }

        validateOptions(instrument, errors);
        validateItems(instrument, errors);
        validateScoring(instrument, errors);
        validateBands(instrument, errors);

        return List.copyOf(errors);
    }

    private static void validateOptions(Instrument instrument, List<String> errors) {
        List<Instrument.AnswerOption> options = instrument.answerOptions();
        if (options.size() < 2) {
            errors.add("至少要有两个选项");
            return;
        }
        Set<String> codes = new HashSet<>();
        int expected = 0;
        for (int i = 0; i < options.size(); i++) {
            Instrument.AnswerOption option = options.get(i);
            if (blank(option.label())) {
                errors.add("第 " + (i + 1) + " 个选项缺少文案");
            }
            if (option.ordinal() != expected) {
                errors.add("选项序数必须从 0 连续递增：第 " + (i + 1) + " 个是 " + option.ordinal()
                        + "，应为 " + expected);
            }
            expected++;
            if (!blank(option.code()) && !codes.add(option.code())) {
                errors.add("选项编码重复：" + option.code());
            }
        }
    }

    private static void validateItems(Instrument instrument, List<String> errors) {
        List<Instrument.Item> items = instrument.items();
        if (items.isEmpty()) {
            errors.add("量表至少要有一道题");
            return;
        }
        Set<String> linkIds = new HashSet<>();
        int scored = 0;
        for (int i = 0; i < items.size(); i++) {
            Instrument.Item item = items.get(i);
            String where = "第 " + (i + 1) + " 题";
            if (blank(item.linkId())) {
                errors.add(where + "缺少 linkId");
            } else if (!linkIds.add(item.linkId())) {
                errors.add("linkId 重复：" + item.linkId());
            }
            if (blank(item.text())) {
                errors.add(where + "（" + item.linkId() + "）缺少题干");
            }
            if (blank(item.itemCode())) {
                errors.add(where + "（" + item.linkId() + "）缺少条目编码：无法与外部量表对齐");
            }
            if (item.scored()) scored++;
            if (item.safetyItem()) {
                if (!Instrument.Item.SAFETY_HOLD.equals(item.safety())) {
                    errors.add(where + "（" + item.linkId() + "）的 safety 只支持 hold，实际是 "
                            + item.safety());
                }
                if (!item.required()) {
                    errors.add(where + "（" + item.linkId() + "）是安全题，必须 required："
                            + "允许跳过等于允许漏判");
                }
            }
        }
        if (scored == 0) {
            errors.add("没有任何计分题，总分永远是 0");
        }
    }

    private static void validateScoring(Instrument instrument, List<String> errors) {
        Instrument.Scoring scoring = instrument.scoring();
        if (scoring == null) {
            errors.add("缺少 scoring");
            return;
        }
        if (!Instrument.Scoring.SUM.equals(scoring.type())) {
            errors.add("暂只支持求和计分，实际是：" + scoring.type());
        }
        if (blank(scoring.totalCode())) {
            errors.add("缺少总分编码（如 LOINC 44261-6）");
        }
    }

    private static void validateBands(Instrument instrument, List<String> errors) {
        List<Instrument.Band> bands = instrument.bands();
        if (bands.isEmpty()) {
            errors.add("缺少分档，分数没法解释");
            return;
        }
        Set<String> codes = new HashSet<>();
        int previous = -1;
        for (int i = 0; i < bands.size(); i++) {
            Instrument.Band band = bands.get(i);
            String where = "第 " + (i + 1) + " 档";
            if (blank(band.code())) {
                errors.add(where + "缺少 code");
            } else if (!codes.add(band.code())) {
                errors.add("分档 code 重复：" + band.code());
            }
            if (blank(band.label())) {
                errors.add(where + "（" + band.code() + "）缺少档位名称");
            }
            if (blank(band.evidence())) {
                errors.add(where + "（" + band.code() + "）缺少出处：阈值必须能指回文献");
            }
            if (band.max() <= previous) {
                errors.add(where + "（" + band.code() + "）的上限必须严格递增："
                        + band.max() + " 不大于前一档 " + previous);
            }
            previous = band.max();
        }
        int maxTotal = instrument.maxTotal();
        if (!bands.isEmpty() && bands.get(bands.size() - 1).max() != maxTotal) {
            errors.add("最后一档上限应为理论最高分 " + maxTotal + "，实际是 "
                    + bands.get(bands.size() - 1).max() + "：否则最高分落在档外");
        }
    }

    private static boolean blank(String value) {
        return value == null || value.isBlank();
    }
}
