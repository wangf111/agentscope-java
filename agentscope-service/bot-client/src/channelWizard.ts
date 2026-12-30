export function validateChannelWizardStep(input: {
  step: 1 | 2;
  editing: boolean;
  defaultAgentId: string;
  appKey: string;
  appSecret: string;
}): string | null {
  if (input.step !== 1) return null;
  if (!input.defaultAgentId.trim()) {
    return input.editing ? "请选择默认接待 Bot。" : "请填写默认接待 Bot、App Key 和 App Secret。";
  }
  if (!input.editing && (!input.appKey.trim() || !input.appSecret)) {
    return "请填写默认接待 Bot、App Key 和 App Secret。";
  }
  return null;
}
