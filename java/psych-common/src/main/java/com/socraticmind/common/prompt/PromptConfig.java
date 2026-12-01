package com.socraticmind.common.prompt;

/**
 * 可运营的提示词与检索参数。
 *
 * 门外与知识问答的默认提示词原来写死在 classpath，管理员改不了；这里把它们变成一份可保存的数据，
 * 与规则/话术一样由后台维护。版本号每次保存 +1，配合 updatedBy 留痕。
 */
public record PromptConfig(
        int version,
        String updatedAt,
        String updatedBy,
        String freeChat,
        String knowledgeAnswer,
        int knowledgeTopK,
        /**
         * 走到门外时的第一句话。以前写死在 FreeChatFlow 里——阶段话术能改，
         * 唯独"推开那扇门听到的第一句"不能。它属于门外这一套，所以放在这里，
         * 与门外提示词一起保存、一起留痕。
         */
        String freeGreeting
) {

    public static final int DEFAULT_TOP_K = 4;

    public PromptConfig {
        freeChat = freeChat == null ? "" : freeChat;
        knowledgeAnswer = knowledgeAnswer == null ? "" : knowledgeAnswer;
        freeGreeting = freeGreeting == null ? "" : freeGreeting.trim();
        if (knowledgeTopK <= 0) knowledgeTopK = DEFAULT_TOP_K;
    }
}
