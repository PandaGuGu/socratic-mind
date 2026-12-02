package com.socraticmind.app.web;

import jakarta.servlet.http.HttpServletRequest;
import org.springframework.stereotype.Controller;
import org.springframework.web.bind.annotation.GetMapping;

/**
 * 让 /assessment 这个短地址直接打开量表页。
 *
 * <p>与其他前台页同一条规则：Spring Boot 只给根路径做 welcome page，
 * 子目录不会自动落到 index.html，所以显式重定向一次；静态资源仍由 classpath:/static 提供。
 *
 * <p>量表页是独立入口而不是房间里的一个环节：它要在"开始之前"和"结束之后"都能进，
 * 而房间的一次对话有明确的开头与结尾——把量表塞进流程里会同时破坏这两件事。
 */
@Controller
public class AssessmentPageController {

    @GetMapping({"/assessment", "/assessment/"})
    public String page(HttpServletRequest request) {
        String query = request.getQueryString();
        return "redirect:/assessment/index.html" + (query == null || query.isBlank() ? "" : "?" + query);
    }
}
