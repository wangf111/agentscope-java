export function validateChannelWizardStep(input: {
  step: 1 | 2 | 3;
  editing: boolean;
  defaultAgentId: string;
  appKey: string;
  appSecret: string;
}): string | null {
  if (input.step === 1) {
    if (!input.defaultAgentId.trim()) return "请先选择要接待的 Bot。";
    return null;
  }
  if (input.step === 2) {
    if (!input.editing && (!input.appKey.trim() || !input.appSecret)) {
      return "请填写钉钉应用的 App Key 和 App Secret。";
    }
    return null;
  }
  return null;
}
