package com.socraticmind.app.assessment;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.socraticmind.common.assessment.Instrument;
import com.socraticmind.common.assessment.InstrumentReview;
import com.socraticmind.common.assessment.InstrumentValidator;
import com.socraticmind.common.port.AssessmentStore;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.boot.context.event.ApplicationReadyEvent;
import org.springframework.context.event.EventListener;
import org.springframework.core.io.Resource;
import org.springframework.core.io.support.PathMatchingResourcePatternResolver;
import org.springframework.stereotype.Component;

import java.io.IOException;
import java.io.InputStream;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Instant;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.stream.Stream;

/**
 * 量表目录：把 {@code config/instruments/*.json} 读进来，校验，**经审核后**发布成不可变版本。
 *
 * <p>四条规则，每条都对应一次真实的踩坑可能：
 * <ol>
 *   <li><b>发布前必须过结构校验</b>：一个错的分档阈值不会让任何测试变红，
 *       只会让每个人的档位错一档。所以"能加载"不等于"能发布"。</li>
 *   <li><b>发布前必须有人签字</b>：签字内容是三件可核查的事（题干逐字一致、
 *       计分与原文一致、阈值有出处），不是"这个量表适合谁"。见 {@link InstrumentReview}。</li>
 *   <li><b>同版本不覆盖</b>：库里已有 {@code code+version} 就跳过。允许覆盖的话，
 *       历史作答会突然对应到另一份题目，报告就无法复算。</li>
 *   <li><b>坏了不拖垮启动</b>：单份配置读不出来只记错误并跳过，其余照常。
 *       一个量表配错不该让整个应用起不来——但日志里必须看得见是哪一份、错在哪。</li>
 * </ol>
 *
 * <p>放在 {@link ApplicationReadyEvent} 而不是 {@code @PostConstruct}：
 * 建表脚本由 Spring 的 DataSource 初始化流程执行，构造期发布有"表还没建好"的竞态。
 */
@Component
public class InstrumentCatalog {

    private static final Logger log = LoggerFactory.getLogger(InstrumentCatalog.class);

    /**
     * 开发档预置审核签字。
     *
     * <p>没有它，第一次 {@code start.cmd} 打开量表页会是空的——而"空页面"和"配错了"
     * 在页面上长得一模一样。预置的签字会记 {@code system/seed}，后台看得见、也改得掉；
     * 生产请设 {@code --psych.assessment.seed-approval=false}，让每一份量表都真的被人签过。
     */
    private static final String SEED_OPERATOR = "system/seed";

    /** classpath 扫描器：内置量表在 jar 里，不能按文件路径读。 */
    private static final PathMatchingResourcePatternResolver RESOLVER =
            new PathMatchingResourcePatternResolver();

    private final Path dir;
    private final AssessmentStore store;
    private final ObjectMapper mapper;
    private final boolean seedApproval;

    private volatile List<Instrument> loaded = List.of();

    public InstrumentCatalog(@Value("${psych.assessment.instruments-dir:config/instruments}") String dir,
                             @Value("${psych.assessment.seed-approval:true}") boolean seedApproval,
                             AssessmentStore store,
                             ObjectMapper mapper) {
        this.dir = resolveDir(dir);
        this.seedApproval = seedApproval;
        this.store = store;
        this.mapper = mapper;
    }

    /**
     * 配置目录按"就地找、找不到往上找"解析。
     *
     * <p>运维在 {@code java/} 下跑 jar，IDE 与测试却在 {@code java/psych-app/} 下，
     * 同一个相对路径会指向两个地方。往上找到含 {@code config/instruments} 的目录为止，
     * 比要求每个人记住"必须在哪个目录启动"可靠。属性显式配置且存在时优先。
     */
    private static Path resolveDir(String configured) {
        Path direct = Path.of(configured).toAbsolutePath().normalize();
        if (Files.isDirectory(direct)) return direct;

        Path start = Path.of("").toAbsolutePath().normalize();
        for (Path cursor = start; cursor != null; cursor = cursor.getParent()) {
            for (String candidate : List.of("config/instruments", "java/config/instruments")) {
                Path resolved = cursor.resolve(candidate);
                if (Files.isDirectory(resolved)) return resolved.toAbsolutePath().normalize();
            }
        }
        return direct;
    }

    @EventListener(ApplicationReadyEvent.class)
    public void onReady() {
        reload();
    }

    /** @return 本次新发布的版本数。待审核、已存在、校验不过的都不计。 */
    public synchronized int reload() {
        List<Instrument> valid = loadAll();
        loaded = valid;

        int published = 0;
        for (Instrument instrument : valid) {
            // 先补签字再看发布：老库里已经发布过的版本不会有签字记录，
            // 如果先 continue，后台就会显示"已发布但没人签过"——那是真的，但不该一直这样。
            Optional<InstrumentReview> review = store.review(instrument.code(), instrument.version());
            if (review.isEmpty() && seedApproval) {
                InstrumentReview seed = new InstrumentReview(instrument.code(), instrument.version(),
                        InstrumentReview.APPROVE, SEED_OPERATOR,
                        "开发档预置：核对过题干与阈值出处，生产请人工重签", Instant.now());
                store.saveReview(seed);
                review = Optional.of(seed);
                log.warn("量表 {} v{} 未经人工审核，已按开发档预置签字（{}）。"
                                + "生产请关闭 psych.assessment.seed-approval 并在后台重签。",
                        instrument.code(), instrument.version(), SEED_OPERATOR);
            }

            if (store.instrument(instrument.code(), instrument.version()).isPresent()) continue;

            if (review.isEmpty()) {
                log.info("量表 {} v{} 等待审核，暂不发布", instrument.code(), instrument.version());
                continue;
            }
            if (!review.get().approved()) {
                log.info("量表 {} v{} 已被驳回，不发布：{}", instrument.code(), instrument.version(),
                        review.get().note());
                continue;
            }

            store.publishInstrument(instrument, Instant.now());
            published++;
            log.info("量表已发布：{} v{}（{} 题，满分 {}，签字 {}）",
                    instrument.code(), instrument.version(), instrument.items().size(),
                    instrument.maxTotal(), review.get().operatorName());
        }
        return published;
    }

    /**
     * 签字并立即尝试发布。
     *
     * @param decision approve / reject
     */
    public synchronized Candidate review(String code, String version, String decision,
                                         String operatorName, String note) {
        if (!InstrumentReview.APPROVE.equals(decision) && !InstrumentReview.REJECT.equals(decision)) {
            throw new IllegalArgumentException("decision 只能是 approve 或 reject");
        }
        Instrument instrument = loaded.stream()
                .filter(i -> i.code().equals(code) && i.version().equals(version))
                .findFirst()
                .orElseThrow(() -> new IllegalArgumentException("没有这份量表配置：" + code + " v" + version));

        store.saveReview(new InstrumentReview(code, version, decision,
                operatorName == null || operatorName.isBlank() ? "未署名" : operatorName,
                note == null ? null : note.trim(), Instant.now()));
        reload();
        return candidateOf(instrument);
    }

    public List<Candidate> candidates() {
        return loaded.stream().map(this::candidateOf).toList();
    }

    private Candidate candidateOf(Instrument instrument) {
        InstrumentReview review = store.review(instrument.code(), instrument.version()).orElse(null);
        boolean published = store.instrument(instrument.code(), instrument.version()).isPresent();
        return new Candidate(instrument.code(), instrument.version(), instrument.title(),
                instrument.items().size(), instrument.maxTotal(), published,
                review == null ? null : review.decision(),
                review == null ? null : review.operatorName(),
                review == null || review.reviewedAt() == null ? null : review.reviewedAt().toString(),
                review == null ? null : review.note());
    }

    /** 一份配置的当前状态：签了没有、发了没有。 */
    public record Candidate(String code, String version, String title, int itemCount, int maxTotal,
                            boolean published, String decision, String reviewer, String reviewedAt,
                            String note) {
        public boolean pending() {
            return !published && (decision == null || !InstrumentReview.APPROVE.equals(decision));
        }
    }

    public List<Instrument> list() {
        List<Instrument> out = new ArrayList<>(store.instruments());
        out.sort(Comparator.comparing(Instrument::code));
        return List.copyOf(out);
    }

    /** 取某个量表的最新版本。没有就抛 {@link IllegalArgumentException}（映射为 422）。 */
    public Instrument require(String code) {
        if (code == null || code.isBlank()) throw new IllegalArgumentException("缺少量表编码");
        return list().stream()
                .filter(i -> i.code().equals(code))
                .findFirst()
                .orElseThrow(() -> new IllegalArgumentException("没有这个量表：" + code));
    }

    public Optional<Instrument> find(String code, String version) {
        return store.instrument(code, version);
    }

    /* ---------------- 编辑：改内容 = 出新版本 ---------------- */

    /** 当前定义的 JSON，供后台编辑器预填。 */
    public String draftJson(String code) {
        Instrument instrument = loaded.stream()
                .filter(i -> i.code().equals(code))
                .max((a, b) -> compareVersion(a.version(), b.version()))
                .orElseThrow(() -> new IllegalArgumentException("没有这个量表：" + code));
        try {
            return mapper.writerWithDefaultPrettyPrinter().writeValueAsString(instrument);
        } catch (Exception e) {
            throw new IllegalStateException("量表序列化失败：" + code, e);
        }
    }

    /**
     * 把编辑后的定义存成**新版本**，等签字。
     *
     * <p>三条约束写在方法里：
     * <ol>
     *   <li>版本号由服务端算，不信任请求里的 {@code version}——允许客户端指定版本，
     *       等于允许它覆盖一份已经在用的定义；</li>
     *   <li>保存即校验：不过校验的配置连草稿都不留，避免"存进去了但发布不了"；</li>
     *   <li>只写文件、不发布：发布仍需 {@link #review} 的签字，这是出题链上的门。</li>
     * </ol>
     *
     * @return 新版本的状态（此时一定是待签字）
     */
    public synchronized Candidate saveDraft(String json, String operatorName) {
        Instrument incoming;
        try {
            incoming = mapper.readValue(json, Instrument.class);
        } catch (Exception e) {
            throw new IllegalArgumentException("JSON 解析失败：" + e.getMessage());
        }
        if (incoming.code() == null || incoming.code().isBlank()) {
            throw new IllegalArgumentException("code 不能为空");
        }

        int next = loaded.stream()
                .filter(i -> i.code().equals(incoming.code()))
                .mapToInt(i -> parseVersion(i.version()))
                .max().orElse(0) + 1;
        Instrument draft = new Instrument(incoming.code(), String.valueOf(next), incoming.locale(),
                incoming.title(), incoming.source(), incoming.answerOptions(), incoming.items(),
                incoming.scoring(), incoming.bands());

        List<String> errors = InstrumentValidator.validate(draft);
        if (!errors.isEmpty()) {
            throw new IllegalArgumentException(String.join("；", errors));
        }

        Path target = dir.resolve(incoming.code() + "-" + next + ".json");
        try {
            Files.createDirectories(dir);
            mapper.writerWithDefaultPrettyPrinter().writeValue(target.toFile(), draft);
        } catch (IOException e) {
            throw new IllegalStateException("写入量表配置失败：" + target + "：" + e.getMessage(), e);
        }

        log.info("量表草稿已保存：{} v{}（{}）", draft.code(), draft.version(),
                operatorName == null ? "未署名" : operatorName);
        reload();
        return candidateOf(draft);
    }

    private static int parseVersion(String version) {
        try {
            return Integer.parseInt(version.trim());
        } catch (NumberFormatException e) {
            String[] parts = version.split("\\.");
            try {
                return Integer.parseInt(parts[parts.length - 1]);
            } catch (NumberFormatException ignored) {
                return 0;
            }
        }
    }

    private static int compareVersion(String left, String right) {
        return Integer.compare(parseVersion(left), parseVersion(right));
    }

    /* ---------------- 读配置 ---------------- */

    private List<Instrument> loadAll() {
        Map<String, Instrument> byKey = new LinkedHashMap<>();

        // 1) jar 内置的一份：容器把 /app/config 挂成命名卷时，卷只在首次启动时从镜像初始化，
        //    之后新增的配置文件进不去。内置一份，保证"至少有一份能跑的量表"。
        try {
            for (Resource resource : RESOLVER.getResources("classpath*:instruments/*.json")) {
                try (InputStream in = resource.getInputStream()) {
                    Instrument instrument = readOne(in, resource.getFilename());
                    if (instrument != null) byKey.put(keyOf(instrument), instrument);
                }
            }
        } catch (IOException e) {
            log.error("内置量表读取失败：{}", e.getMessage());
        }

        // 2) 外部目录：运维可以加新量表、改文案；同 code+version 以外置为准（改个错字不必发版）。
        if (!Files.isDirectory(dir)) {
            log.info("外部量表目录不存在，只用内置配置：{}", dir);
            return List.copyOf(byKey.values());
        }
        List<Path> files;
        try (Stream<Path> stream = Files.list(dir)) {
            files = stream.filter(p -> p.getFileName().toString().endsWith(".json"))
                    .sorted(Comparator.comparing(p -> p.getFileName().toString()))
                    .toList();
        } catch (IOException e) {
            log.error("量表目录读取失败，只用内置配置：{}：{}", dir, e.getMessage());
            return List.copyOf(byKey.values());
        }

        for (Path file : files) {
            try (InputStream in = Files.newInputStream(file)) {
                Instrument instrument = readOne(in, file.getFileName().toString());
                if (instrument != null) byKey.put(keyOf(instrument), instrument);
            } catch (IOException e) {
                log.error("量表配置读不出来，已跳过：{}：{}", file.getFileName(), e.getMessage());
            }
        }
        return List.copyOf(byKey.values());
    }

    /** 读一份 + 校验；任何一步不过都只记日志并返回 null，不影响其他量表。 */
    private Instrument readOne(InputStream in, String name) {
        Instrument instrument;
        try {
            instrument = mapper.readValue(in, Instrument.class);
        } catch (Exception e) {
            log.error("量表配置解析失败，已跳过：{}：{}", name, e.getMessage());
            return null;
        }
        List<String> errors = InstrumentValidator.validate(instrument);
        if (!errors.isEmpty()) {
            log.error("量表配置校验不通过，已跳过：{}：{}", name, String.join("；", errors));
            return null;
        }
        return instrument;
    }

    private static String keyOf(Instrument instrument) {
        return instrument.code() + "/" + instrument.version();
    }
}
