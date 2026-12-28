import { tokenizeInlineMarkdown } from "./groupInlineMarkdown";
import { splitFencedCode } from "./markdownSegments";

function renderInline(text: string, keyPrefix: string) {
  return tokenizeInlineMarkdown(text).map((tok, i) => {
    const key = keyPrefix + "-" + i;
    if (tok.type === "strong") return <strong key={key}>{tok.text}</strong>;
    if (tok.type === "em") return <em key={key}>{tok.text}</em>;
    if (tok.type === "code") return <code key={key}>{tok.text}</code>;
    if (tok.type === "mention") {
      return (
        <span className="mention-tag" key={key}>
          {tok.text}
        </span>
      );
    }
    return <span key={key}>{tok.text}</span>;
  });
}

export function InlineMarkdown({ text }: { text: string }) {
  const segments = splitFencedCode(text);
  return (
    <>
      {segments.map((segment, index) =>
        segment.type === "code" ? (
          <pre className="group-md-pre" key={"code-" + index}>
            {segment.text}
          </pre>
        ) : (
          <span key={"text-" + index}>{renderInline(segment.text, "t" + index)}</span>
        ),
      )}
    </>
  );
}
