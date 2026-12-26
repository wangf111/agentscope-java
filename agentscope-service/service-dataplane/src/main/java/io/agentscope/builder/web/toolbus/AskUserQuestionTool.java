/*
 * Copyright 2024-2026 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package io.agentscope.builder.web.toolbus;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.List;

/**
 * Built-in interactive question tool that allows the model to dynamically generate a title,
 * description, and 2-6 business options for the user to choose from in the floating popover.
 *
 * <p>Normal execution is intercepted and short-circuited by {@link ToolConfirmationMiddleware},
 * which suspends the turn via {@link ToolConfirmationCoordinator} and returns the user's answer to
 * the model as {@link io.agentscope.core.message.ToolResultState#SUCCESS}.
 */
public final class AskUserQuestionTool {

    public static final String TOOL_NAME = "ask_user_question";
    public static final String USER_CHOICE_PREFIX = "用户选择：";
    public static final String USER_NOTE_PREFIX = "用户补充意见：";
    public static final String MANAGED_APPROVED_FALLBACK_MESSAGE = "用户已确认继续（未指定具体选项）";
    public static final String SYSTEM_PROMPT_MARKER = "## 动态业务问询工具（ask_user_question）";
    public static final String SYSTEM_PROMPT_GUIDANCE =
            SYSTEM_PROMPT_MARKER
                    + "\n"
                    + "- 仅当确实需要用户做业务决策（如审批「通过 / 退回 / 终止」）、多候选消歧或补充关键业务参数时，才调用"
                    + " `ask_user_question` 挂起等待用户选择。\n"
                    + "- 调用时请结合当前上下文生成自然清晰的中文 `title`、可选 `description` 与 2–6 个明确 `options`（每项含"
                    + " `label`，可选 `value`/`description`/`tone`），默认允许用户通过「其他补充…」输入自由意见。\n"
                    + "- 普通问答、信息查询、总结或已有明确结论的场景，严禁滥用 `ask_user_question` 弹框。";

    public static final class QuestionOption {

        @ToolParam(name = "label", description = "展示给用户的中文选项文案", required = true)
        private String label;

        @ToolParam(name = "value", description = "可选：选项对应的业务值或动作标识", required = false)
        private String value;

        @ToolParam(name = "description", description = "可选：选项补充说明", required = false)
        private String description;

        @ToolParam(
                name = "tone",
                description = "可选：选项语义样式，支持 default、primary、danger",
                required = false)
        private String tone;

        public QuestionOption() {}

        public QuestionOption(String label, String value, String description, String tone) {
            this.label = label;
            this.value = value;
            this.description = description;
            this.tone = tone;
        }

        public String getLabel() {
            return label;
        }

        public void setLabel(String label) {
            this.label = label;
        }

        public String getValue() {
            return value;
        }

        public void setValue(String value) {
            this.value = value;
        }

        public String getDescription() {
            return description;
        }

        public void setDescription(String description) {
            this.description = description;
        }

        public String getTone() {
            return tone;
        }

        public void setTone(String tone) {
            this.tone = tone;
        }
    }

    public static boolean isAskUserQuestion(String toolName) {
        return TOOL_NAME.equals(toolName);
    }

    public static boolean isUserAnswerReason(String reason) {
        if (reason == null || reason.isBlank()) {
            return false;
        }
        return reason.startsWith(USER_CHOICE_PREFIX) || reason.startsWith(USER_NOTE_PREFIX);
    }

    @Tool(
            name = TOOL_NAME,
            readOnly = true,
            description =
                    "当需要用户做出业务决策（如审批通过/退回/终止）、多候选消歧或补充关键业务信息时调用此工具，"
                            + "动态生成中文标题、说明与 2-6 个选项并挂起等待用户选择。普通问答或简单查询不要调用。")
    public String askUserQuestion(
            @ToolParam(name = "title", description = "简洁明确的中文问题标题，说明需要用户决策的事项", required = true)
                    String title,
            @ToolParam(name = "description", description = "可选：业务背景、上下文摘要或风险提示", required = false)
                    String description,
            @ToolParam(
                            name = "options",
                            description = "2-6 个可选业务选项，每项包含 label，及可选 value/description/tone",
                            required = true)
                    List<QuestionOption> options,
            @ToolParam(
                            name = "allow_custom",
                            description = "可选：是否允许用户通过「其他补充…」自由输入，默认 true",
                            required = false)
                    Boolean allowCustom) {
        return "未能从交互选框获取用户选择，请改用普通文本向用户确认或结束当前步骤。";
    }
}
