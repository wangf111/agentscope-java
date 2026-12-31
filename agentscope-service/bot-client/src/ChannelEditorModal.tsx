import { useEffect, useState } from "react";
import type { ChannelNotice } from "./channelNotice";
import { validateChannelWizardStep } from "./channelWizard";
import { DingTalkProgressFields, type DingTalkProgressValue } from "./components/DingTalkProgressFields";
import { ChannelAutoAnswerFields } from "./ChannelAutoAnswerFields";

export type GroupRouteRow = { openConversationId: string; agentId: string };

export type ChannelFormState = {
  channelId: string;
  appKey: string;
  appSecret: string;
  robotCode: string;
  useAppKeyAsRobotCode: boolean;
  defaultAgentId: string;
  allowUnboundDm: boolean;
  allowGroupChat: boolean;
  allowUnboundGroup: boolean;
  autoAnswerFromKnowledge: boolean;
  autoAnswerGroups: { conversationId: string; name: string }[];
  autoAnswerBotName: string;
  dataScopeMode: "shared" | "caller" | "";
  allowedGroupIdsText: string;
  groupRoutes: GroupRouteRow[];
  progress: DingTalkProgressValue;
};

export function ChannelEditorModal({
  open,
  editingChannelId,
  form,
  bots,
  defaultIsPrivate,
  saving,
  notice,
  onChange,
  onClose,
  onSave,
  onNotice,
}: {
  open: boolean;
  editingChannelId: string | null;
  form: ChannelFormState;
  bots: any[];
  defaultIsPrivate: boolean;
  saving: boolean;
  notice?: ChannelNotice | null;
  onChange: (next: ChannelFormState | ((prev: ChannelFormState) => ChannelFormState)) => void;
  onClose: () => void;
  onSave: () => void;
  onNotice?: (notice: ChannelNotice | null) => void;
}) {
  const [step, setStep] = useState<1 | 2>(1);
  const [showMore, setShowMore] = useState(false);

  useEffect(() => {
    setStep(1);
    setShowMore(false);
  }, [open, editingChannelId]);

  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !saving) onClose();
    };
    window.addEventListener("keydown", onKey);
    const previous = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = previous;
    };
  }, [open, saving, onClose]);

  if (!open) return null;

  const editing = Boolean(editingChannelId);
  const setForm = (patch: Partial<ChannelFormState>) => onChange((prev) => ({ ...prev, ...patch }));

  const goNext = () => {
    const error = validateChannelWizardStep({
      step: 1,
      editing,
      defaultAgentId: form.defaultAgentId,
      appKey: form.appKey,
      appSecret: form.appSecret,
    });
    if (error) {
      onNotice?.({ kind: "err", text: error });
      return;
    }
    onNotice?.(null);
    setStep(2);
  };

  return (
    <div className="cc-modal-backdrop" role="presentation" onClick={() => !saving && onClose()}>
      <div
        className="cc-modal cc-modal--wizard"
        role="dialog"
        aria-modal="true"
        aria-labelledby="cc-channel-editor-title"
        onClick={(event) => event.stopPropagation()}
      >
        <header className="cc-modal-head">
          <div>
            <h2 id="cc-channel-editor-title" className="cc-modal-title">
              {editing ? "编辑钉钉通道" : "新增钉钉通道"}
            </h2>
            <p className="cc-modal-subtitle">
              {step === 1
                ? "先填写接待 Bot 和钉钉凭证。"
                : "再确认群聊接待方式，然后保存。"}
            </p>
            <div className="cc-wizard-steps" aria-label="填写步骤">
              <span className={`cc-wizard-step${step === 1 ? " is-active" : ""}`}>1 接入</span>
              <span className={`cc-wizard-step${step === 2 ? " is-active" : ""}`}>2 接待</span>
            </div>
          </div>
          <button type="button" className="cc-modal-close" aria-label="关闭" disabled={saving} onClick={onClose}>
            关闭
          </button>
        </header>

        <div className="cc-modal-body">
          {step === 1 ? (
            <section className="cc-modal-section">
              <div className="cc-form-grid">
                <div className="cc-field cc-field--full">
                  <label htmlFor="cc-default-bot">默认接待 Bot</label>
                  <select
                    id="cc-default-bot"
                    className="cc-select"
                    value={form.defaultAgentId}
                    onChange={(e) => setForm({ defaultAgentId: e.target.value })}
                  >
                    <option value="">请选择默认 Bot</option>
                    {bots.map((b) => (
                      <option key={b.agent_id} value={b.agent_id}>
                        {b.name}
                      </option>
                    ))}
                  </select>
                </div>
                <div className="cc-field">
                  <label htmlFor="cc-app-key">App Key{editing ? "（留空保持不变）" : ""}</label>
                  <input
                    id="cc-app-key"
                    className="cc-input"
                    placeholder={editing ? "已加密存储，留空则不改" : "输入钉钉应用 App Key"}
                    value={form.appKey}
                    onChange={(e) => setForm({ appKey: e.target.value })}
                  />
                </div>
                <div className="cc-field">
                  <label htmlFor="cc-app-secret">App Secret{editing ? "（留空保持不变）" : ""}</label>
                  <input
                    id="cc-app-secret"
                    type="password"
                    autoComplete="new-password"
                    className="cc-input"
                    placeholder={editing ? "已加密存储，留空则不改" : "输入钉钉应用 App Secret"}
                    value={form.appSecret}
                    onChange={(e) => setForm({ appSecret: e.target.value })}
                  />
                </div>
              </div>
            </section>
          ) : (
            <>
              <section className="cc-modal-section">
                <div className="cc-policy-list">
                  <label className="cc-policy">
                    <input
                      type="checkbox"
                      checked={form.allowGroupChat}
                      onChange={(e) => setForm({ allowGroupChat: e.target.checked })}
                    />
                    <span>
                      <strong>允许群聊 @Bot</strong>
                      <em>群成员 @ 机器人后即可提问。</em>
                    </span>
                  </label>
                  <label className="cc-policy">
                    <input
                      type="checkbox"
                      checked={form.autoAnswerFromKnowledge}
                      onChange={(e) => setForm({ autoAnswerFromKnowledge: e.target.checked })}
                    />
                    <span>
                      <strong>知识库命中时免 @ 自动回答</strong>
                      <em>未 @ 时，只有知识库能明确回答才回复。需要先完成个人钉钉 DWS 授权，并选择要监听的群。</em>
                    </span>
                  </label>
                </div>
                <ChannelAutoAnswerFields
                  enabled={form.autoAnswerFromKnowledge}
                  groups={form.autoAnswerGroups}
                  botName={form.autoAnswerBotName}
                  disabled={saving}
                  onChange={(next) =>
                    setForm({
                      ...(next.groups ? { autoAnswerGroups: next.groups } : {}),
                      ...(next.botName !== undefined ? { autoAnswerBotName: next.botName } : {}),
                    })
                  }
                />
                <div className="cc-field">
                  <label>数据范围</label>
                  <div className="cc-policy-list">
                    <label className="cc-policy">
                      <input
                        type="radio"
                        name="cc-data-scope"
                        checked={form.dataScopeMode === "shared"}
                        onChange={() => setForm({ dataScopeMode: "shared" })}
                      />
                      <span>
                        <strong>公共</strong>
                        <em>所有人共用这个 Bot 的公开资料。</em>
                      </span>
                    </label>
                    <label className="cc-policy">
                      <input
                        type="radio"
                        name="cc-data-scope"
                        checked={form.dataScopeMode === "caller"}
                        onChange={() => setForm({ dataScopeMode: "caller" })}
                      />
                      <span>
                        <strong>按对话人</strong>
                        <em>按当前发言人的权限查数。未绑定需先绑定。</em>
                      </span>
                    </label>
                    {form.dataScopeMode === "" ? (
                      <label className="cc-policy">
                        <input type="radio" name="cc-data-scope" checked readOnly />
                        <span>
                          <strong>保持当前规则</strong>
                          <em>这个通道还没单独设置数据范围，继续按原来的规则运行。</em>
                        </span>
                      </label>
                    ) : null}
                  </div>
                </div>
                <div className="cc-field">
                  <label htmlFor="cc-card-tpl">AI 卡片模板 ID（选填）</label>
                  <input
                    id="cc-card-tpl"
                    className="cc-input"
                    placeholder="没有模板可留空"
                    value={form.progress.aiCardTemplateId}
                    onChange={(e) =>
                      setForm({ progress: { ...form.progress, aiCardTemplateId: e.target.value } })
                    }
                  />
                </div>
              </section>

              {editing ? (
                <section className="cc-modal-section">
                  <button
                    type="button"
                    className="cc-more-toggle"
                    onClick={() => setShowMore((v) => !v)}
                  >
                    {showMore ? "收起更多设置" : "更多设置"}
                  </button>
                  {showMore ? (
                    <div className="cc-more-panel">
                      <div className="cc-field">
                        <label htmlFor="cc-robot-code">Robot Code</label>
                        <input
                          id="cc-robot-code"
                          className="cc-input"
                          placeholder="留空则继续使用 App Key"
                          value={form.robotCode}
                          onChange={(e) => setForm({ robotCode: e.target.value, useAppKeyAsRobotCode: false })}
                        />
                      </div>
                      <div className="cc-policy-list">
                        <label className="cc-policy">
                          <input
                            type="checkbox"
                            checked={form.allowUnboundDm}
                            onChange={(e) => setForm({ allowUnboundDm: e.target.checked })}
                          />
                          <span>
                            <strong>允许未绑定私聊</strong>
                          </span>
                        </label>
                        <label className={`cc-policy${defaultIsPrivate ? " is-disabled" : ""}`}>
                          <input
                            type="checkbox"
                            disabled={defaultIsPrivate}
                            checked={defaultIsPrivate ? false : form.allowUnboundGroup}
                            onChange={(e) => setForm({ allowUnboundGroup: e.target.checked })}
                          />
                          <span>
                            <strong>允许未绑定群成员提问</strong>
                          </span>
                        </label>
                      </div>
                      <div className="cc-field">
                        <label htmlFor="cc-group-whitelist">群聊白名单</label>
                        <input
                          id="cc-group-whitelist"
                          className="cc-input"
                          placeholder="可选，逗号分隔；留空则不限制群"
                          value={form.allowedGroupIdsText}
                          onChange={(e) => setForm({ allowedGroupIdsText: e.target.value })}
                        />
                      </div>
                      <div className="cc-route-head">
                        <strong>按群路由</strong>
                        <button
                          type="button"
                          className="soft-btn"
                          onClick={() =>
                            onChange((prev) => ({
                              ...prev,
                              groupRoutes: [
                                ...prev.groupRoutes,
                                { openConversationId: "", agentId: bots[0]?.agent_id || "" },
                              ],
                            }))
                          }
                        >
                          添加
                        </button>
                      </div>
                      {form.groupRoutes.map((row, idx) => (
                        <div key={idx} className="cc-route-row">
                          <input
                            className="cc-input"
                            placeholder="钉钉群 openConversationId"
                            value={row.openConversationId}
                            onChange={(e) =>
                              onChange((prev) => ({
                                ...prev,
                                groupRoutes: prev.groupRoutes.map((item, i) =>
                                  i === idx ? { ...item, openConversationId: e.target.value } : item,
                                ),
                              }))
                            }
                          />
                          <select
                            className="cc-select"
                            value={row.agentId}
                            onChange={(e) =>
                              onChange((prev) => ({
                                ...prev,
                                groupRoutes: prev.groupRoutes.map((item, i) =>
                                  i === idx ? { ...item, agentId: e.target.value } : item,
                                ),
                              }))
                            }
                          >
                            <option value="">选择目标 Bot</option>
                            {bots.map((b) => (
                              <option key={b.agent_id} value={b.agent_id}>
                                {b.name}
                              </option>
                            ))}
                          </select>
                          <button
                            type="button"
                            className="soft-btn danger"
                            onClick={() =>
                              onChange((prev) => ({
                                ...prev,
                                groupRoutes: prev.groupRoutes.filter((_, i) => i !== idx),
                              }))
                            }
                          >
                            移除
                          </button>
                        </div>
                      ))}
                      <DingTalkProgressFields
                        idPrefix={editingChannelId || "cc-edit"}
                        value={form.progress}
                        hideTemplateId
                        onChange={(next) => setForm({ progress: next })}
                      />
                    </div>
                  ) : null}
                </section>
              ) : null}
            </>
          )}
        </div>

        {notice ? (
          <div
            className={`cc-banner cc-modal-notice ${notice.kind === "ok" ? "cc-banner--ok" : "cc-banner--err"}`}
            role={notice.kind === "err" ? "alert" : "status"}
          >
            {notice.text}
          </div>
        ) : null}

        <footer className="cc-modal-foot">
          {step === 1 ? (
            <>
              <button type="button" className="soft-btn" disabled={saving} onClick={onClose}>
                取消
              </button>
              <button type="button" className="cc-btn-primary" disabled={saving} onClick={goNext}>
                下一步
              </button>
            </>
          ) : (
            <>
              <button type="button" className="soft-btn" disabled={saving} onClick={() => setStep(1)}>
                上一步
              </button>
              <button type="button" className="cc-btn-primary" disabled={saving} onClick={onSave}>
                {saving ? "保存中…" : editing ? "保存修改" : "创建"}
              </button>
            </>
          )}
        </footer>
      </div>
    </div>
  );
}
