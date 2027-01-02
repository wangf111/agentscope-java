import { Fragment, type ReactNode } from "react";
import { tokenizeInlineMarkdown } from "./groupInlineMarkdown";
import { parseMarkdownBlocks, type MarkdownBlock, type TableAlign } from "./markdownBlocks";
import { isWorkspaceFilename, splitWorkspaceFilenames } from "./workspaceFileLink";

export type OpenWorkspaceFile = (filename: string) => void;

function renderFileAwareText(
  text: string,
  keyPrefix: string,
  onOpenFile?: OpenWorkspaceFile,
  busyFile?: string,
): ReactNode[] {
  if (!onOpenFile) return [<span key={keyPrefix}>{text}</span>];
  return splitWorkspaceFilenames(text).map((part, i) => {
    const key = keyPrefix + "-f" + i;
    if (part.type !== "file") return <span key={key}>{part.text}</span>;
    const busy = busyFile === part.text;
    return (
      <button
        key={key}
        type="button"
        className="md-link md-file-link"
        disabled={busy}
        aria-label={"下载 " + part.text}
        onClick={() => onOpenFile(part.text)}
      >
        {busy ? "正在下载…" : part.text}
      </button>
    );
  });
}

function renderInline(
  text: string,
  keyPrefix: string,
  onOpenFile?: OpenWorkspaceFile,
  busyFile?: string,
): ReactNode[] {
  return tokenizeInlineMarkdown(text).flatMap<ReactNode>((tok, i) => {
    const key = keyPrefix + "-" + i;
    if (tok.type === "strong") return [<strong key={key}>{tok.text}</strong>];
    if (tok.type === "em") return [<em key={key}>{tok.text}</em>];
    if (tok.type === "code") {
      if (onOpenFile && isWorkspaceFilename(tok.text)) {
        return renderFileAwareText(tok.text, key, onOpenFile, busyFile);
      }
      return [<code key={key}>{tok.text}</code>];
    }
    if (tok.type === "link") {
      return [
        <a className="md-link" key={key} href={tok.href} target="_blank" rel="noopener noreferrer">
          {tok.text}
        </a>,
      ];
    }
    if (tok.type === "mention") {
      return [
        <span className="mention-tag" key={key}>
          {tok.text}
        </span>,
      ];
    }
    return renderFileAwareText(tok.text, key, onOpenFile, busyFile);
  });
}

function renderLines(
  lines: string[],
  keyPrefix: string,
  onOpenFile?: OpenWorkspaceFile,
  busyFile?: string,
): ReactNode[] {
  return lines.map((line, i) => (
    <Fragment key={keyPrefix + "-l" + i}>
      {i > 0 ? <br /> : null}
      {renderInline(line, keyPrefix + "-" + i, onOpenFile, busyFile)}
    </Fragment>
  ));
}

function alignClass(align: TableAlign): string | undefined {
  if (align === "center") return "md-align-center";
  if (align === "right") return "md-align-right";
  if (align === "left") return "md-align-left";
  return undefined;
}

function renderBlock(
  block: MarkdownBlock,
  index: number,
  onOpenFile?: OpenWorkspaceFile,
  busyFile?: string,
): ReactNode {
  const key = "b" + index;
  switch (block.type) {
    case "heading": {
      const level = Math.min(block.level + 2, 6);
      const Tag = ("h" + level) as "h3" | "h4" | "h5" | "h6";
      return (
        <Tag className={"md-heading md-h" + block.level} key={key}>
          {renderInline(block.text, key, onOpenFile, busyFile)}
        </Tag>
      );
    }
    case "hr":
      return <hr className="md-hr" key={key} />;
    case "code":
      return (
        <div className="md-code-block" key={key}>
          {block.lang ? <div className="md-code-lang">{block.lang}</div> : null}
          <pre className="md-pre">
            <code>{block.code}</code>
          </pre>
        </div>
      );
    case "table":
      return (
        <div className="md-table-wrap" key={key}>
          <table className="md-table">
            <thead>
              <tr>
                {block.header.map((cell, ci) => (
                  <th className={alignClass(block.align[ci])} key={ci}>
                    {renderInline(cell, key + "-th-" + ci, onOpenFile, busyFile)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {block.rows.map((row, ri) => (
                <tr key={ri}>
                  {row.map((cell, ci) => (
                    <td className={alignClass(block.align[ci])} key={ci}>
                      {renderInline(cell, key + "-td-" + ri + "-" + ci, onOpenFile, busyFile)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      );
    case "blockquote":
      return (
        <blockquote className="md-quote" key={key}>
          {renderLines(block.lines, key, onOpenFile, busyFile)}
        </blockquote>
      );
    case "list": {
      const items = block.items.map((item, ii) => (
        <li key={ii}>{renderLines(item.split("\n"), key + "-li-" + ii, onOpenFile, busyFile)}</li>
      ));
      return block.ordered ? (
        <ol className="md-list" start={block.start} key={key}>
          {items}
        </ol>
      ) : (
        <ul className="md-list" key={key}>
          {items}
        </ul>
      );
    }
    case "paragraph":
    default:
      return (
        <p className="md-p" key={key}>
          {renderLines(block.lines, key, onOpenFile, busyFile)}
        </p>
      );
  }
}

/** 统一的安全 Markdown 渲染（1v1 气泡、群聊卡片、委托摘要共用），纯 JSX 渲染，杜绝 HTML 注入。 */
export function InlineMarkdown({
  text,
  compact,
  onOpenFile,
  busyFile,
}: {
  text: string;
  compact?: boolean;
  onOpenFile?: OpenWorkspaceFile;
  busyFile?: string;
}) {
  const blocks = parseMarkdownBlocks(text);
  if (!blocks.length) return null;
  return (
    <div className={compact ? "md-body md-compact" : "md-body"}>
      {blocks.map((block, index) => renderBlock(block, index, onOpenFile, busyFile))}
    </div>
  );
}
