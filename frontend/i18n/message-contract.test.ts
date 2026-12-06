// @vitest-environment node

import { spawnSync } from 'node:child_process';
import {
  copyFileSync,
  mkdirSync,
  mkdtempSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { URL } from 'node:url';
import { describe, expect, it } from 'vitest';
import { messageContractTokens } from '../scripts/message-contract.mjs';
import english from '@/messages/en.json';
import chinese from '@/messages/zh-CN.json';
import russian from '@/messages/ru.json';

describe('translation rendering contracts', () => {
  it.each([
    ['__proto__', '{"__proto__":"reserved"}'],
    ['constructor', '{"nested":{"constructor":"reserved"}}'],
    ['prototype', '{"nested":[{"prototype":"reserved"}]}'],
  ])('rejects the reserved translation key %s', (key, fragment) => {
    const root = mkdtempSync(join(tmpdir(), 'openflare-i18n-'));
    try {
      const script = join(root, 'scripts', 'merge-i18n-fragments.mjs');
      const fragments = join(root, 'messages', 'fragments');
      const name = 'contract.zh-CN.json';
      mkdirSync(join(root, 'scripts'));
      mkdirSync(fragments, { recursive: true });
      copyFileSync(
        new URL('../scripts/merge-i18n-fragments.mjs', import.meta.url),
        script,
      );
      writeFileSync(join(fragments, name), fragment);

      const result = spawnSync(process.execPath, [script], {
        encoding: 'utf8',
        timeout: 5_000,
      });
      expect(result.status, result.error?.message).toBe(1);
      expect(result.stderr).toContain(
        `Reserved translation key "${key}" in ${name}`,
      );
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });

  it('distinguishes translated renderer identifiers from translated prose', () => {
    const source = '$title <websites>Websites</websites> $content';
    expect(
      messageContractTokens('$title <websites>Сайты</websites> $content'),
    ).toEqual(messageContractTokens(source));
    expect(
      messageContractTokens('$заголовок <websites>Сайты</websites> $content'),
    ).not.toEqual(messageContractTokens(source));
    expect(
      messageContractTokens('$title <веб-сайты>Сайты</веб-сайты> $content'),
    ).not.toEqual(messageContractTokens(source));
  });

  it('keeps examples accepted by rate and duration validators copyable', () => {
    const contracts = {
      'proxyRoutes.rateLimitPlaceholder': ['512k', '1m'],
      'proxyRoutes.rateLimitHint': ['512k', '1m'],
      'proxyRoutes.reqLimitPlaceholder': ['10r/s', '100r/m'],
      'proxyRoutes.reqLimitHint': ['10r/s', '100r/m'],
      'proxyRoutes.validation.invalidLimitReq': ['10r/s', '100r/m'],
      'rateLimits.config.limitRateHint': ['512k', '1m'],
      'rateLimits.config.reqPerIpHint': ['10r/s', '100r/m'],
      'rateLimits.config.invalidReq': ['10r/s', '100r/m'],
      'builtinMetadata.configDescriptions.edge_default_limit_req_per_ip': [
        '10r/s',
        '100r/m',
      ],
    };
    for (const [locale, messages] of Object.entries({
      en: english,
      'zh-CN': chinese,
      ru: russian,
    })) {
      for (const [key, tokens] of Object.entries(contracts)) {
        let value: unknown = messages;
        for (const part of key.split('.'))
          value =
            value && typeof value === 'object'
              ? (value as Record<string, unknown>)[part]
              : undefined;
        for (const token of tokens)
          expect(value, `${locale}:${key}`).toContain(token);
      }
    }
  });
});
