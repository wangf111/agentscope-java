package io.agentscope.builder.web.contextopt;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * 一句话建 Bot：把参考链接挂到指定 Bot 的「参考资料」。
 * 经现有主 Bot 管理工具执行入口转发到 Go 控制面，复用 PR #45 的 bot_references 存储（当前用户 + Bot）。
 */
public final class MainBotReferenceTools {

    public static final String TOOL_NAME = "add_bot_reference_link";

    private final MainBotToolClient client;
    private final String sessionId;

    public MainBotReferenceTools(MainBotToolClient client, String sessionId) {
        this.client = client;
        this.sessionId = sessionId == null ? "" : sessionId;
    }

    @Tool(
            name = TOOL_NAME,
            description =
                    "给指定 Bot 的「参考资料」添加一条参考链接（仅 http:// 或 https://）。"
                            + "bot 填 Bot 名称或 ID，新建 Bot 时使用 create_bot 返回的 Bot id。")
    public String addBotReferenceLink(
            @ToolParam(name = "bot", description = "Bot 名称或 ID，新建 Bot 时使用 create_bot 返回的 Bot id")
                    String bot,
            @ToolParam(name = "url", description = "参考链接，必须以 http:// 或 https:// 开头") String url,
            @ToolParam(name = "title", description = "可选，链接标题", required = false) String title) {
        Map<String, Object> args = new LinkedHashMap<>();
        if (bot != null) {
            args.put("bot", bot);
        }
        if (url != null) {
            args.put("url", url);
        }
        if (title != null && !title.isBlank()) {
            args.put("title", title);
        }
        return client.execute(sessionId, TOOL_NAME, args);
    }
}
