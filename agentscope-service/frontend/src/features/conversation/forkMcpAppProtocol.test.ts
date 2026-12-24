/*
 * Copyright 2024-2026 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import { describe, expect, it } from 'vitest';
import {
  initializeResult,
  injectMcpAppCsp,
  parseToolArguments,
  toCallToolResult,
} from './forkMcpAppProtocol';

describe('forkMcpAppProtocol', () => {
  it('parses tool arguments and wraps tool results for ext-apps', () => {
    expect(parseToolArguments('{"mode":"create"}')).toEqual({ mode: 'create' });
    const result = toCallToolResult('{"ok":true}');
    expect(result.structuredContent).toEqual({ ok: true });
    expect(result.content).toEqual([{ type: 'text', text: '{"ok":true}' }]);
  });

  it('answers ui/initialize and injects CSP for esm.sh apps', () => {
    const init = initializeResult('bgi__data_show_contract_oa_invoice_create', 'data_show_contract_oa_invoice_create');
    expect(init.protocolVersion).toBe('2025-11-21');
    expect((init.hostCapabilities as { serverTools?: unknown }).serverTools).toEqual({});
    const html = injectMcpAppCsp('<html><head></head><body></body></html>', [], ['http://10.49.52.78']);
    expect(html).toContain('https://esm.sh');
    expect(html).toContain('http://10.49.52.78');
  });
});
