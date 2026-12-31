import { BotAvatarPreview } from "./BotFace";
import {
  BOT_AVATAR_COLORS,
  BOT_AVATAR_SHAPES,
  botAvatarSvg,
  randomBotAvatar,
  type BotAvatarSpec,
} from "./botAvatarSpec";

export function BotAvatarPicker({
  spec,
  onChange,
}: {
  spec: BotAvatarSpec;
  onChange: (next: BotAvatarSpec) => void;
}) {
  return (
    <div className="bot-avatar-picker">
      <div className="bot-avatar-shapes" role="listbox" aria-label="选择头像形状">
        {BOT_AVATAR_SHAPES.map((shape) => (
          <button
            key={shape}
            type="button"
            role="option"
            aria-selected={spec.shape === shape}
            aria-label={`形状 ${shape}`}
            className={`bot-avatar-shape${spec.shape === shape ? " active" : ""}`}
            onClick={() => onChange({ ...spec, shape })}
            dangerouslySetInnerHTML={{ __html: botAvatarSvg({ shape, color: spec.color }, 36) }}
          />
        ))}
        <button
          type="button"
          className="bot-avatar-shape bot-avatar-shuffle"
          aria-label="随机换一个头像"
          onClick={() => onChange(randomBotAvatar())}
        >
          <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true">
            <path d="M16 4h4v4M20 4l-6 6M8 20H4v-4M4 20l6-6M14 14l6 6M4 4l5 5" />
          </svg>
        </button>
      </div>
      <div className="bot-avatar-colors" role="listbox" aria-label="选择头像颜色">
        {BOT_AVATAR_COLORS.map((color) => (
          <button
            key={color}
            type="button"
            role="option"
            aria-selected={spec.color === color}
            aria-label={`颜色 ${color}`}
            className={`bot-avatar-color${spec.color === color ? " active" : ""}`}
            style={{ background: color }}
            onClick={() => onChange({ ...spec, color })}
          />
        ))}
      </div>
    </div>
  );
}

export function BotAvatarEditor({
  spec,
  onChange,
}: {
  spec: BotAvatarSpec;
  onChange: (next: BotAvatarSpec) => void;
}) {
  return (
    <div className="bot-avatar-editor">
      <BotAvatarPreview spec={spec} />
      <BotAvatarPicker spec={spec} onChange={onChange} />
    </div>
  );
}
