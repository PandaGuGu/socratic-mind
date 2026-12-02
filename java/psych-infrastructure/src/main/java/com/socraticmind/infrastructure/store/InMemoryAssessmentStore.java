package com.socraticmind.infrastructure.store;

import com.socraticmind.common.assessment.AssessmentAnswer;
import com.socraticmind.common.assessment.AssessmentRun;
import com.socraticmind.common.assessment.Instrument;
import com.socraticmind.common.assessment.InstrumentReview;
import com.socraticmind.common.port.AssessmentStore;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.stereotype.Component;

import java.time.Instant;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;

/** 内存实现：单机开发与测试用。语义与 JDBC 档一致——尤其是"同版本不覆盖、同题覆盖"。 */
@Component
@ConditionalOnProperty(name = "psych.db.enabled", havingValue = "false", matchIfMissing = true)
public class InMemoryAssessmentStore implements AssessmentStore {

    private final Map<String, Instrument> instruments = new ConcurrentHashMap<>();
    private final Map<String, AssessmentRun> runs = new ConcurrentHashMap<>();
    private final Map<String, AssessmentAnswer> answers = new ConcurrentHashMap<>();
    private final Map<String, InstrumentReview> reviews = new ConcurrentHashMap<>();
    private final java.util.List<MoodCheck> moods = java.util.Collections.synchronizedList(new java.util.ArrayList<>());

    @Override
    public void publishInstrument(Instrument instrument, Instant at) {
        instruments.putIfAbsent(key(instrument.code(), instrument.version()), instrument);
    }

    @Override
    public Optional<Instrument> instrument(String code, String version) {
        return Optional.ofNullable(instruments.get(key(code, version)));
    }

    @Override
    public List<Instrument> instruments() {
        Map<String, Instrument> latest = new java.util.LinkedHashMap<>();
        for (Instrument candidate : instruments.values()) {
            latest.merge(candidate.code(), candidate,
                    (a, b) -> compareVersion(a.version(), b.version()) >= 0 ? a : b);
        }
        return latest.values().stream()
                .sorted(Comparator.comparing(Instrument::code))
                .toList();
    }

    @Override
    public void createRun(AssessmentRun run) {
        runs.put(run.id(), run);
    }

    @Override
    public void updateRun(AssessmentRun run) {
        runs.put(run.id(), run);
    }

    @Override
    public Optional<AssessmentRun> findRun(String id) {
        return Optional.ofNullable(runs.get(id));
    }

    @Override
    public void saveAnswer(AssessmentAnswer answer) {
        answers.put(key(answer.runId(), answer.linkId()), answer);
    }

    @Override
    public List<AssessmentAnswer> answers(String runId) {
        List<AssessmentAnswer> out = new ArrayList<>();
        for (AssessmentAnswer answer : answers.values()) {
            if (answer.runId().equals(runId)) out.add(answer);
        }
        out.sort(Comparator.comparing(AssessmentAnswer::linkId));
        return out;
    }

    @Override
    public List<AssessmentRun> runsByOwner(String ownerId, int limit) {
        return runs.values().stream()
                .filter(r -> r.ownerId().equals(ownerId))
                .sorted(Comparator.comparing(AssessmentRun::startedAt).reversed())
                .limit(Math.max(1, limit))
                .toList();
    }

    @Override
    public List<AssessmentRun> recent(int limit) {
        return runs.values().stream()
                .sorted(Comparator.comparing(AssessmentRun::startedAt).reversed())
                .limit(Math.max(1, limit))
                .toList();
    }

    @Override
    public void saveReview(InstrumentReview review) {
        reviews.put(key(review.code(), review.version()), review);
    }

    @Override
    public Optional<InstrumentReview> review(String code, String version) {
        return Optional.ofNullable(reviews.get(key(code, version)));
    }

    @Override
    public List<InstrumentReview> reviews() {
        return List.copyOf(reviews.values());
    }

    @Override
    public void saveMoodCheck(MoodCheck check) {
        moods.add(check);
    }

    @Override
    public List<MoodCheck> moodChecks(String ownerId, java.time.Instant from) {
        return moods.stream()
                .filter(m -> m.ownerId().equals(ownerId))
                .filter(m -> from == null || !m.at().isBefore(from))
                .sorted(Comparator.comparing(MoodCheck::at))
                .toList();
    }

    private static String key(String a, String b) {
        return a + "/" + b;
    }

    /** 版本按数字段比较：1.10 要排在 1.9 之后，字符串比较会反过来。 */
    static int compareVersion(String left, String right) {
        String[] a = left.split("\\.");
        String[] b = right.split("\\.");
        for (int i = 0; i < Math.max(a.length, b.length); i++) {
            int x = i < a.length ? parseIntOrZero(a[i]) : 0;
            int y = i < b.length ? parseIntOrZero(b[i]) : 0;
            if (x != y) return Integer.compare(x, y);
        }
        return 0;
    }

    private static int parseIntOrZero(String value) {
        try {
            return Integer.parseInt(value.trim());
        } catch (NumberFormatException e) {
            return 0;
        }
    }
}
