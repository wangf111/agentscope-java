export type CredentialFormLike = {
  formId?: string;
  status?: string;
};

export function messageMentionsCredentialForm(msg: { content?: unknown } | null | undefined, formId: string): boolean {
  if (!formId || !msg) return false;
  try {
    return JSON.stringify(msg.content ?? "").includes(formId);
  } catch {
    return false;
  }
}

/** 同一 formId 只保留一条，后出现的记录覆盖先前状态。 */
export function dedupeCredentialForms<T extends CredentialFormLike>(forms: T[]): T[] {
  const byId = new Map<string, T>();
  for (const form of forms || []) {
    const id = String(form?.formId || "");
    if (!id) continue;
    byId.set(id, form);
  }
  return [...byId.values()];
}

/** 每个凭证表单只锚定到最后一条提到它的消息。返回 messageIndex -> forms。 */
export function anchorCredentialForms<T extends CredentialFormLike>(
  messages: Array<{ content?: unknown }>,
  forms: T[],
): { anchored: Map<number, T[]>; unanchored: T[] } {
  const unique = dedupeCredentialForms(forms);
  const anchored = new Map<number, T[]>();
  const unanchored: T[] = [];
  for (const form of unique) {
    const formId = String(form.formId || "");
    let last = -1;
    messages.forEach((msg, index) => {
      if (messageMentionsCredentialForm(msg, formId)) last = index;
    });
    if (last < 0) {
      unanchored.push(form);
      continue;
    }
    const list = anchored.get(last) || [];
    list.push(form);
    anchored.set(last, list);
  }
  return { anchored, unanchored };
}
