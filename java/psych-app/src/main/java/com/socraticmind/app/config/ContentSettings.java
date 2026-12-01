package com.socraticmind.app.config;

import org.springframework.boot.context.properties.ConfigurationProperties;
import org.springframework.stereotype.Component;

import java.util.List;

/**
 * 页面上的"例子"与"推荐问题"：运营想改的两块文案。
 *
 * 以前它们写死在 room.js 与 knowledge.js 里，改一句话要重新打包发版；
 * 而同一时期阶段话术、提示词、安全话术早就能在后台改。这里把它们放进配置，
 * 类里的默认值只是兜底（和 RagService 的 PROMPT_FALLBACK 一个姿态）。
 *
 * 在 application.yml 里覆盖：
 * <pre>
 * psych:
 *   content:
 *     room-seeds:
 *       - 下周要去医院复查，一想到就紧张
 *     knowledge-suggestions:
 *       - 焦虑和恐惧有什么区别？
 * </pre>
 */
@Component
@ConfigurationProperties(prefix = "psych.content")
public class ContentSettings {

    /**
     * 首次进房间时纸片上的三个例子。
     *
     * 挑的都是"具体、可答、不预设结论"的事：不问"你抑郁吗"，而是问一个时刻。
     * 它们会在第一次回答之后消失，所以宁可普通也不要精妙。
     */
    private List<String> roomSeeds = List.of(
            "下周要组会汇报，一想到就手心出汗",
            "和室友有点别扭，说不清",
            "就是睡不着，脑子停不下来");

    /**
     * 知识页的推荐问题。
     *
     * 只放两类：常见求助入口，和一条**往求助走**的入口。
     * "如何预防自杀"这类问法虽然答得上，但把它摆在每个访客面前，
     * 等于替一个只是来查焦虑的人先提了这个念头；需要的人仍可自己搜，答案照给。
     */
    private List<String> knowledgeSuggestions = List.of(
            "焦虑症有哪些常见症状？",
            "抑郁症的治疗方法有哪些？",
            "认知行为疗法的核心是什么？",
            "哪些因素会影响心理健康？",
            "出现自杀念头时应该找谁帮忙？");

    public List<String> getRoomSeeds() {
        return roomSeeds;
    }

    public void setRoomSeeds(List<String> roomSeeds) {
        this.roomSeeds = roomSeeds == null || roomSeeds.isEmpty() ? this.roomSeeds : List.copyOf(roomSeeds);
    }

    public List<String> getKnowledgeSuggestions() {
        return knowledgeSuggestions;
    }

    public void setKnowledgeSuggestions(List<String> knowledgeSuggestions) {
        this.knowledgeSuggestions = knowledgeSuggestions == null || knowledgeSuggestions.isEmpty()
                ? this.knowledgeSuggestions
                : List.copyOf(knowledgeSuggestions);
    }
}
