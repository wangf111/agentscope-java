import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import ForkMarkdown from './ForkMarkdown';

describe('ForkMarkdown', () => {
  it('renders GFM tables as HTML tables', () => {
    const html = renderToStaticMarkup(
      <ForkMarkdown>{`| 流程 | 状态 |
| --- | --- |
| 领料申请 | 待审批 |`}</ForkMarkdown>,
    );
    expect(html).toContain('<table>');
    expect(html).toContain('领料申请');
    expect(html).toContain('待审批');
    expect(html).not.toContain('| 流程 | 状态 |');
  });
});
