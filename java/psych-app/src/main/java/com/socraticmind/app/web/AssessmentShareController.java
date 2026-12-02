package com.socraticmind.app.web;

import com.socraticmind.app.assessment.AssessmentReportService;
import com.socraticmind.app.assessment.AssessmentShareService;
import com.socraticmind.common.port.AssessmentStore;
import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;

/**
 * 公开的报告读取：凭链接看一次，不需要登录。
 *
 * <p>与会话分享同一套语义：已使用 / 已过期 / 已撤回一律 410，不区分原因；
 * 打开即占用，两个标签页同时开只有一个能成。
 *
 * <p>报告里刻意不包含：owner 的标识、账号、设备、其他施测的 id。
 * 拿到链接的人只需要看这一次测量，不需要知道它还属于谁、还能不能顺着找到别的。
 */
@RestController
@RequestMapping("/api/share/assessment")
public class AssessmentShareController {

    private final AssessmentShareService shares;
    private final AssessmentStore store;
    private final AssessmentReportService reports;

    public AssessmentShareController(AssessmentShareService shares, AssessmentStore store,
                                     AssessmentReportService reports) {
        this.shares = shares;
        this.store = store;
        this.reports = reports;
    }

    @GetMapping("/{token}")
    public ResponseEntity<AssessmentReportService.Report> read(@PathVariable String token) {
        var opened = shares.open(token);
        if (opened.isEmpty()) return ResponseEntity.status(HttpStatus.GONE).build();

        return store.findRun(opened.get().runId())
                .filter(run -> run.submitted())
                .map(reports::build)
                .map(ResponseEntity::ok)
                // 链接对应的一次施测被删或被撤回：同样按"不再可用"处理。
                .orElseGet(() -> ResponseEntity.status(HttpStatus.GONE).build());
    }
}
