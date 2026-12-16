import { describe, expect, it } from 'vitest';

import {
  buildConnectorDockerCommand,
  buildConnectorInstallScriptCommand,
  getTunnelStatusTone,
  splitCommaOrLineList,
} from '@/app/(main)/tunnels/components/tunnel-utils';

describe('F16 tunnel status utilities', () => {
  it('maps tunnel statuses to semantic tones and parses multi-entry input', () => {
    expect(getTunnelStatusTone('online')).toBe('success');
    expect(getTunnelStatusTone('draining')).toBe('warning');
    expect(getTunnelStatusTone('quarantined')).toBe('danger');
    expect(getTunnelStatusTone('unknown')).toBe('info');

    expect(
      splitCommaOrLineList(' a.example.com, b.example.com\n c.example.com '),
    ).toEqual(['a.example.com', 'b.example.com', 'c.example.com']);

    expect(
      buildConnectorInstallScriptCommand(
        'https://panel.example.com/',
        'oftok1_abc',
      ),
    ).toContain("--token 'oftok1_abc'");
  });

  it('uses the fork installer and image for OpenFlared', () => {
    const server = 'https://panel.example.com';
    const token = 'oftok1_abc';
    const image = 'ghcr.io/xiaolong-taiwan/longshang-openflared:latest';

    expect(buildConnectorInstallScriptCommand(server, token)).toContain(
      'https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/install-openflared.sh',
    );
    const lines = buildConnectorDockerCommand(server, token).split('\n');
    expect(lines[0]).toBe(`docker pull ${image}`);
    expect(lines.at(-1)).toBe(`  ${image}`);
  });
});
