import { botAvatarSvg, resolveBotAvatar, type BotAvatarSpec } from "./botAvatarSpec";

export function BotAvatar({
  name,
  url,
  large,
  size,
}: {
  name: string;
  url?: string;
  large?: boolean;
  size?: number;
}) {
  const resolved = resolveBotAvatar(name, url);
  const px = size || (large ? 80 : 40);
  if ("image" in resolved) {
    return (
      <div className={`avatar bot-avatar${large ? " lg" : ""}`} style={size ? { width: px, height: px } : undefined}>
        <img src={resolved.image} alt={name} width={px} height={px} />
      </div>
    );
  }
  return (
    <div
      className={`avatar bot-avatar${large ? " lg" : ""}`}
      style={size ? { width: px, height: px } : undefined}
      title={name}
      dangerouslySetInnerHTML={{ __html: botAvatarSvg(resolved, px) }}
    />
  );
}

export function BotAvatarPreview({ spec, size = 88 }: { spec: BotAvatarSpec; size?: number }) {
  return (
    <div
      className="bot-avatar-preview"
      style={{ width: size, height: size }}
      dangerouslySetInnerHTML={{ __html: botAvatarSvg(spec, size) }}
    />
  );
}
