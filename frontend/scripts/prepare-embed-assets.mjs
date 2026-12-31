import { createHash } from 'node:crypto';
import { readdir, readFile, writeFile } from 'node:fs/promises';
import { extname, join, relative, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { brotliCompress, constants, gzip } from 'node:zlib';

const root = new URL('../out/', import.meta.url);
const compressGzip = promisify(gzip);
const compressBrotli = promisify(brotliCompress);
const compressible = new Set(['.css', '.html', '.js', '.json', '.svg', '.txt']);
const representations = {};

const files = await readdir(root, { recursive: true, withFileTypes: true });
const paths = files
  .filter(
    (file) =>
      file.isFile() &&
      file.name !== 'asset-representations.json' &&
      compressible.has(extname(file.name)),
  )
  .map((file) => join(file.parentPath, file.name));
const rootPath = fileURLToPath(root);
if (paths.length === 0) throw new Error('Embedded frontend output is empty');

function etag(body) {
  return `"${createHash('sha256').update(body).digest('base64url')}"`;
}

// Process one file at a time so large route payloads do not accumulate in RAM.
for (const path of paths.sort()) {
  const body = await readFile(path);
  const variants = { identity: etag(body) };
  if (body.length >= 1024) {
    for (const [encoding, extension, compressed] of [
      [
        'br',
        'br',
        await compressBrotli(body, {
          params: { [constants.BROTLI_PARAM_QUALITY]: 4 },
        }),
      ],
      ['gzip', 'gz', await compressGzip(body)],
    ]) {
      if (compressed.length >= body.length) continue;
      await writeFile(`${path}.${extension}`, compressed);
      variants[encoding] = etag(compressed);
    }
  }
  representations[relative(rootPath, path).split(sep).join('/')] = variants;
}

await writeFile(
  new URL('asset-representations.json', root),
  JSON.stringify(representations),
);
