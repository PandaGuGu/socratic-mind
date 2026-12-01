package com.socraticmind.app.web;

import com.socraticmind.app.config.ContentSettings;
import com.socraticmind.session.CbtStage;
import com.socraticmind.session.MoodScale;
import org.springframework.http.CacheControl;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;

import java.time.Duration;
import java.util.List;

/**
 * 页面需要、但不该由页面自己写死的那点东西：五步叫什么、情绪刻度多长、
 * 第一次进来看到的例子、知识页推荐问什么。
 *
 * 为什么要有这个接口：
 * <ul>
 *   <li><b>阶段标签</b>以前在前端有 5 份拷贝（房间、账号、后台两张表），
 *       改一个标签要改五处，加一个阶段会在界面上露出英文枚举名；</li>
 *   <li><b>情绪刻度</b>的 11 个按钮、"≤3 进关注"分别写在 JS 与 CSS 里；</li>
 *   <li><b>示例回答与推荐问题</b>是运营最想改的两块文案，却只能改代码重新发版。</li>
 * </ul>
 *
 * 公开接口、不带身份：这些内容本来就印在每个访客看到的页面上。
 * 允许缓存 5 分钟——它们不是实时数据，而首屏多一次往返不值得。
 */
@RestController
@RequestMapping("/api")
public class ContentController {

    public record StageMeta(String stage, String label, int visibleIndex) {
        static StageMeta of(CbtStage stage) {
            return new StageMeta(stage.name(), stage.label(), stage.visibleIndex());
        }
    }

    public record ContentView(
            List<StageMeta> stages,
            int moodMin,
            int moodMax,
            int moodWatchAt,
            List<String> roomSeeds,
            List<String> knowledgeSuggestions
    ) {
    }

    private final ContentSettings content;

    public ContentController(ContentSettings content) {
        this.content = content;
    }

    @GetMapping("/content")
    public ResponseEntity<ContentView> content() {
        ContentView view = new ContentView(
                CbtStage.STONES.stream().map(StageMeta::of).toList(),
                MoodScale.MIN, MoodScale.MAX, MoodScale.WATCH_AT,
                content.getRoomSeeds(), content.getKnowledgeSuggestions());
        return ResponseEntity.ok()
                .cacheControl(CacheControl.maxAge(Duration.ofMinutes(5)).cachePublic())
                .body(view);
    }
}
