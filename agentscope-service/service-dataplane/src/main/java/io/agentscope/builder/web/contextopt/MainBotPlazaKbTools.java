package io.agentscope.builder.web.contextopt;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Category J (Part 1): Bot Plaza &amp; Shared Knowledge Base tools (17 tools).
 */
public final class MainBotPlazaKbTools {

    private final MainBotToolClient client;
    private final String sessionId;

    public MainBotPlazaKbTools(MainBotToolClient client, String sessionId) {
        this.client = client;
        this.sessionId = sessionId == null ? "" : sessionId;
    }

    private String call(String toolName, Object... kv) {
        Map<String, Object> args = new LinkedHashMap<>();
        for (int i = 0; i + 1 < kv.length; i += 2) {
            if (kv[i + 1] != null) {
                args.put(String.valueOf(kv[i]), kv[i + 1]);
            }
        }
        return client.execute(sessionId, toolName, args);
    }

    // Plaza (9)
    @Tool(name = "list_plaza_listings", description = "浏览或搜索 Bot 广场已上架的 Bot 列表。")
    public String listPlazaListings(
            @ToolParam(name = "query", description = "可选搜索关键词", required = false) String query,
            @ToolParam(name = "category", description = "可选分类", required = false) String category) {
        return call("list_plaza_listings", "query", query, "category", category);
    }

    @Tool(name = "get_plaza_listing_package", description = "查看广场上架 Bot 的配置包详情（含技能、连接器与简介）。")
    public String getPlazaListingPackage(
            @ToolParam(name = "listing", description = "广场条目标题或 ID") String listing) {
        return call("get_plaza_listing_package", "listing", listing);
    }

    @Tool(name = "install_plaza_bot", description = "从 Bot 广场一键安装/订阅指定 Bot 到当前用户工作区。")
    public String installPlazaBot(
            @ToolParam(name = "listing", description = "广场条目标题或 ID") String listing,
            @ToolParam(name = "name", description = "可选，安装后的自定义 Bot 名称", required = false)
                    String name) {
        return call("install_plaza_bot", "listing", listing, "name", name);
    }

    @Tool(name = "export_bot_package", description = "导出指定 Bot 的脱敏配置包摘要（不含任何密钥）。")
    public String exportBotPackage(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot) {
        return call("export_bot_package", "bot", bot);
    }

    @Tool(name = "preview_bot_publish", description = "预览将指定 Bot 发布到广场前的脱敏检查结果。")
    public String previewBotPublish(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot) {
        return call("preview_bot_publish", "bot", bot);
    }

    @Tool(name = "submit_bot_to_plaza", description = "提交指定 Bot 上架广场的审核申请（需用户确认）。")
    public String submitBotToPlaza(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "title", description = "广场展示名称", required = false) String title,
            @ToolParam(name = "summary", description = "广场简介", required = false) String summary) {
        return call("submit_bot_to_plaza", "bot", bot, "title", title, "summary", summary);
    }

    @Tool(name = "publish_bot_to_plaza_directly", description = "管理员直接将指定 Bot 发布到 Bot 广场（需用户确认）。")
    public String publishBotToPlazaDirectly(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "title", description = "广场展示名称", required = false) String title,
            @ToolParam(name = "summary", description = "广场简介", required = false) String summary) {
        return call(
                "publish_bot_to_plaza_directly", "bot", bot, "title", title, "summary", summary);
    }

    @Tool(name = "list_plaza_submissions", description = "查看 Bot 广场待审核/历史提交申请列表。")
    public String listPlazaSubmissions(
            @ToolParam(
                            name = "status",
                            description = "可选：pending | approved | rejected",
                            required = false)
                    String status) {
        return call("list_plaza_submissions", "status", status == null ? "" : status);
    }

    @Tool(name = "review_plaza_submission", description = "审核员/管理员通过或驳回 Bot 广场上架申请（需用户确认）。")
    public String reviewPlazaSubmission(
            @ToolParam(name = "submission_id", description = "上架申请 ID") String submissionId,
            @ToolParam(name = "decision", description = "approve 或 reject") String decision,
            @ToolParam(name = "comment", description = "可选审批意见", required = false) String comment) {
        return call(
                "review_plaza_submission",
                "submission_id",
                submissionId,
                "decision",
                decision,
                "comment",
                comment);
    }

    // Shared KB (8)
    @Tool(name = "list_shared_kbs", description = "查看当前可见的共享资料库列表。")
    public String listSharedKbs(
            @ToolParam(name = "query", description = "可选搜索关键词", required = false) String query) {
        return call("list_shared_kbs", "query", query == null ? "" : query);
    }

    @Tool(name = "preview_shared_kb_document", description = "预览共享资料库中指定文档的摘要片段。")
    public String previewSharedKbDocument(
            @ToolParam(name = "kb", description = "资料库名称或 ID") String kb,
            @ToolParam(name = "doc_id", description = "文档 ID") String docId) {
        return call("preview_shared_kb_document", "kb", kb, "doc_id", docId);
    }

    @Tool(name = "save_shared_kb", description = "新建或更新共享资料库元信息（需用户确认）。")
    public String saveSharedKb(
            @ToolParam(name = "id", description = "可选，更新时传已有资料库 ID", required = false) String id,
            @ToolParam(name = "name", description = "资料库名称") String name,
            @ToolParam(name = "description", description = "说明", required = false)
                    String description,
            @ToolParam(
                            name = "scope",
                            description = "范围：public | department | personal",
                            required = false)
                    String scope) {
        return call(
                "save_shared_kb",
                "id",
                id,
                "name",
                name,
                "description",
                description,
                "scope",
                scope);
    }

    @Tool(name = "delete_shared_kb", description = "删除指定共享资料库（硬边界删除操作，需确认）。")
    public String deleteSharedKb(@ToolParam(name = "kb", description = "资料库名称或 ID") String kb) {
        return call("delete_shared_kb", "kb", kb);
    }

    @Tool(name = "delete_shared_kb_document", description = "删除共享资料库中的指定文档（硬边界删除操作，需确认）。")
    public String deleteSharedKbDocument(
            @ToolParam(name = "kb", description = "资料库名称或 ID") String kb,
            @ToolParam(name = "doc_id", description = "文档 ID") String docId) {
        return call("delete_shared_kb_document", "kb", kb, "doc_id", docId);
    }

    @Tool(name = "list_bot_shared_kbs", description = "查看指定 Bot 已挂载的共享资料库列表。")
    public String listBotSharedKbs(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot) {
        return call("list_bot_shared_kbs", "bot", bot);
    }

    @Tool(name = "bind_bot_shared_kb", description = "将指定共享资料库挂载到指定 Bot。")
    public String bindBotSharedKb(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "kb", description = "资料库名称或 ID") String kb) {
        return call("bind_bot_shared_kb", "bot", bot, "kb", kb);
    }

    @Tool(name = "unbind_bot_shared_kb", description = "解除指定 Bot 与共享资料库的挂载。")
    public String unbindBotSharedKb(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "kb", description = "资料库名称或 ID") String kb) {
        return call("unbind_bot_shared_kb", "bot", bot, "kb", kb);
    }
}
