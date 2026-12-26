import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import {
  ASK_USER_QUESTION_TOOL_NAME,
  DEFAULT_DYNAMIC_QUESTION_TITLE,
  EMPTY_OPTIONS_FALLBACK_HINT,
  MAX_DYNAMIC_QUESTION_OPTIONS,
  OTHER_NOTE_PREFIX,
  USER_CHOICE_PREFIX,
  clampQuestionPageIndex,
  formatOtherNoteMessage,
  formatUserChoiceMessage,
  isDynamicQuestionTool,
  isEditableTarget,
  normalizeDynamicQuestionInput,
  parseUserAnswerMessage,
  stepQuestionPageIndex,
} from "./src/floatingQuestion.ts";

test("FloatingQuestionPopover has zero import dependency on toolConfirmation", () => {
  const popoverSource = fs.readFileSync(
    path.join(process.cwd(), "src/components/FloatingQuestionPopover.tsx"),
    "utf8",
  );
  assert.equal(popoverSource.includes("toolConfirmation"), false);
  assert.equal(popoverSource.includes("../floatingQuestion"), true);
});

test("isDynamicQuestionTool matches ask_user_question only", () => {
  assert.equal(isDynamicQuestionTool(ASK_USER_QUESTION_TOOL_NAME), true);
  assert.equal(isDynamicQuestionTool(" ask_user_question "), true);
  assert.equal(isDynamicQuestionTool("dingtalk__approve"), false);
  assert.equal(isDynamicQuestionTool(""), false);
  assert.equal(isDynamicQuestionTool(null), false);
});

test("normalizeDynamicQuestionInput maps 3 approval options (通过/退回/终止) without raw tool details", () => {
  const q = normalizeDynamicQuestionInput("tu-q1", {
    title: "请选择采购申请单审批意见",
    description: "单号 PO-2026-0881，金额 18.5 万元，需确认后续流转方向。",
    options: [
      { label: "通过", value: "approve", description: "同意采购并进入付款流程", tone: "primary" },
      { label: "退回", value: "return", description: "退回申请人补齐比价材料", tone: "default" },
      { label: "终止", value: "terminate", description: "直接作废本次采购单", tone: "danger" },
    ],
    allow_custom: true,
  });

  assert.equal(q.id, "tu-q1");
  assert.equal(q.title, "请选择采购申请单审批意见");
  assert.equal(q.options.length, 3);
  assert.deepEqual(
    q.options.map((o) => [o.label, o.value, o.tone]),
    [
      ["通过", "approve", "primary"],
      ["退回", "return", "default"],
      ["终止", "terminate", "danger"],
    ],
  );
  assert.equal(q.allowCustom, true);
  assert.equal(q.detailTitle, undefined);
  assert.equal(q.detailBadge, undefined);
  assert.equal(q.detailContent, undefined);
});

test("normalizeDynamicQuestionInput filters blank labels and caps options at 6", () => {
  const q = normalizeDynamicQuestionInput("tu-q2", {
    title: "   ",
    options: [
      { label: "   " },
      "",
      { label: "方案一" },
      { label: "方案二", value: "plan_2" },
      { label: "方案三" },
      { label: "方案四" },
      { label: "方案五" },
      { label: "方案六" },
      { label: "方案七（应被裁剪）" },
      { label: "方案八（应被裁剪）" },
    ],
  });

  assert.equal(q.title, DEFAULT_DYNAMIC_QUESTION_TITLE);
  assert.equal(q.options.length, MAX_DYNAMIC_QUESTION_OPTIONS);
  assert.equal(q.options[0].label, "方案一");
  assert.equal(q.options[0].value, "方案一");
  assert.equal(q.options[1].value, "plan_2");
  assert.equal(q.options[5].label, "方案六");
});

test("normalizeDynamicQuestionInput forces allowCustom=true and adds fallback hint when options are empty", () => {
  const q = normalizeDynamicQuestionInput("tu-q-empty", {
    title: "请补充审批备注",
    options: [{ label: "" }, { label: "   " }],
    allow_custom: false,
  });

  assert.equal(q.options.length, 0);
  assert.equal(q.allowCustom, true);
  assert.ok(q.description?.includes(EMPTY_OPTIONS_FALLBACK_HINT));
});

test("formatUserChoiceMessage, formatOtherNoteMessage and parseUserAnswerMessage round-trip cleanly", () => {
  const choiceWithValue = formatUserChoiceMessage(1, { label: "退回", value: "return" });
  assert.equal(choiceWithValue, `${USER_CHOICE_PREFIX}2 退回（value=return）`);
  assert.deepEqual(parseUserAnswerMessage(choiceWithValue), {
    kind: "choice",
    text: "2 退回（value=return）",
  });

  const choiceSameValue = formatUserChoiceMessage(0, { label: "通过", value: "通过" });
  assert.equal(choiceSameValue, `${USER_CHOICE_PREFIX}1 通过`);

  const note = formatOtherNoteMessage("  请先补齐供应商三方比价单  ");
  assert.equal(note, `${OTHER_NOTE_PREFIX}请先补齐供应商三方比价单`);
  assert.deepEqual(parseUserAnswerMessage(note), {
    kind: "note",
    text: "请先补齐供应商三方比价单",
  });
  assert.equal(formatOtherNoteMessage("   "), "");
  assert.deepEqual(parseUserAnswerMessage("会话已终止"), { kind: "other", text: "会话已终止" });
});

test("clampQuestionPageIndex, stepQuestionPageIndex and isEditableTarget behave safely", () => {
  assert.equal(clampQuestionPageIndex(-1, 3), 0);
  assert.equal(clampQuestionPageIndex(9, 3), 2);
  assert.equal(stepQuestionPageIndex(0, 1, 3), 1);
  assert.equal(stepQuestionPageIndex(0, -1, 3), 0);
  assert.equal(isEditableTarget({ tagName: "INPUT" }), true);
  assert.equal(isEditableTarget({ tagName: "TEXTAREA" }), true);
  assert.equal(isEditableTarget({ tagName: "DIV", isContentEditable: true }), true);
  assert.equal(isEditableTarget({ tagName: "BUTTON" }), false);
});
