package com.socraticmind.app.web;

import jakarta.servlet.http.HttpServletRequest;
import org.springframework.stereotype.Controller;
import org.springframework.web.bind.annotation.GetMapping;

/**
 * 让 /report 这个短地址打开报告页。
 *
 * <p>报告页与会话分享页（/share/）分开：那份是"这一轮对话长什么样"，
 * 这份是"这一次测量怎么来的"。硬塞进一个页面会让两边都开始解释不属于自己的东西。
 * 两者共用同一种钥匙：一次性 token 放在查询串里，看一次即失效。
 */
@Controller
public class ReportPageController {

    @GetMapping({"/report", "/report/"})
    public String page(HttpServletRequest request) {
        String query = request.getQueryString();
        return "redirect:/report/index.html" + (query == null || query.isBlank() ? "" : "?" + query);
    }
}
