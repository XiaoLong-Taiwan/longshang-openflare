import { readFileSync, writeFileSync, readdirSync } from 'node:fs';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const fragmentsDir = resolve(root, 'messages/fragments');

function deepMerge(target, source) {
  for (const [key, value] of Object.entries(source)) {
    const current = Object.getOwnPropertyDescriptor(target, key)?.value;
    if (
      value &&
      typeof value === 'object' &&
      !Array.isArray(value) &&
      current &&
      typeof current === 'object' &&
      !Array.isArray(current)
    ) {
      deepMerge(current, value);
    } else {
      Object.defineProperty(target, key, {
        value,
        enumerable: true,
        configurable: true,
        writable: true,
      });
    }
  }
  return target;
}

function mergeLocale(locale) {
  const mainPath = resolve(root, `messages/${locale}.json`);
  // 主包是纯生成物：从空对象开始合并全部 fragment（fragments 为唯一源）
  const data = {};
  const suffix = `.${locale}.json`;
  for (const name of readdirSync(fragmentsDir).sort()) {
    if (!name.endsWith(suffix)) continue;
    const frag = JSON.parse(
      readFileSync(resolve(fragmentsDir, name), 'utf8'),
      (key, value) => {
        if (
          key === '__proto__' ||
          key === 'constructor' ||
          key === 'prototype'
        ) {
          throw new Error(`Reserved translation key "${key}" in ${name}`);
        }
        return value;
      },
    );
    deepMerge(data, frag);
    console.log(`merged ${name}`);
  }
  writeFileSync(mainPath, `${JSON.stringify(data, null, 2)}\n`);
}

mergeLocale('zh-CN');
mergeLocale('en');
mergeLocale('ru');
console.log('fragments merged');
