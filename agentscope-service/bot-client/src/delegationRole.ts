const ROLE_LABELS: Record<string, string> = {
  executor: "执行",
  researcher: "调研",
  research: "调研",
  writer: "文档",
  doc: "文档",
  docs: "文档",
  reviewer: "复验",
  review: "复验",
  analyst: "分析",
  analysis: "分析",
  coordinator: "协调",
  qa: "测试",
  tester: "测试",
  test: "测试",
  fix: "修复",
  fixer: "修复",
  developer: "开发",
  dev: "开发",
  engineer: "开发",
  planner: "规划",
  plan: "规划",
  designer: "设计",
  design: "设计",
  ops: "运维",
  devops: "运维",
};

export function formatDelegationRole(role: string | undefined | null): string {
  const value = String(role || "").trim();
  if (!value) return "执行";
  if (/[\u4e00-\u9fff]/.test(value)) return value;
  return ROLE_LABELS[value.toLowerCase()] || "执行";
}
