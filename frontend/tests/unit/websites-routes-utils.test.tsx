import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { NextIntlClientProvider } from 'next-intl';
import { afterEach, describe, expect, it, vi } from 'vitest';

import {
  findMatchingCertificate,
  getCertificateMatch,
  getCertificateStatus,
} from '@/app/(main)/websites/components/website-utils';
import { WebsiteStatusBadge } from '@/app/(main)/websites/components/status-badge';
import {
  getProxyRouteConfigSection,
  getRouteDomainsLabel,
  getUpstreamSummary,
} from '@/app/(main)/proxy-routes/components/helpers';
import { TimeoutsSection } from '@/app/(main)/proxy-routes/detail/components/timeouts-section';
import { ProxyRouteService } from '@/lib/services/openflare';
import type {
  ProxyRouteItem,
  TlsCertificateItem,
  TlsCertificateListItem,
} from '@/lib/services/openflare';
import { getErrorMessage } from '@/lib/utils';
import { common } from '@/messages/fragments/core.zh-CN.json';
import { proxyRoutes } from '@/messages/fragments/websites.zh-CN.json';

describe('F13 websites, proxy routes, and certificate utilities', () => {
  it('resolves unknown errors safely with fallback', () => {
    expect(getErrorMessage(new Error('network timeout'), 'fallback')).toBe(
      'network timeout',
    );
    expect(getErrorMessage(new Error(''), 'fallback')).toBe('fallback');
    expect(getErrorMessage({ code: 500 }, 'fallback')).toBe('fallback');
  });

  it('renders WebsiteStatusBadge through semantic StatusBadge variants', () => {
    const { container } = render(
      <div>
        <WebsiteStatusBadge label='Valid' tone='success' />
        <WebsiteStatusBadge label='Expired' tone='danger' />
      </div>,
    );
    expect(screen.getByText('Valid')).toBeInTheDocument();
    expect(screen.getByText('Expired')).toBeInTheDocument();
    expect(container.innerHTML).not.toContain('emerald-');
    expect(container.innerHTML).toContain('text-destructive');
  });

  it('evaluates certificate expiry status and prioritizes exact over wildcard SAN matches', () => {
    const t = (key: string, values?: Record<string, string | number>) =>
      `${key}:${values?.days ?? ''}`;

    const future = new Date(
      Date.now() + 90 * 24 * 60 * 60 * 1000,
    ).toISOString();
    const soon = new Date(Date.now() + 5 * 24 * 60 * 60 * 1000).toISOString();
    const expired = new Date(
      Date.now() - 2 * 24 * 60 * 60 * 1000,
    ).toISOString();
    const pastStart = new Date(
      Date.now() - 10 * 24 * 60 * 60 * 1000,
    ).toISOString();

    expect(
      getCertificateStatus({ not_after: future } as TlsCertificateItem, t).tone,
    ).toBe('success');
    expect(
      getCertificateStatus({ not_after: soon } as TlsCertificateItem, t).tone,
    ).toBe('warning');
    expect(
      getCertificateStatus({ not_after: expired } as TlsCertificateItem, t)
        .tone,
    ).toBe('danger');

    const wildcardCert = {
      id: 1,
      dns_names: ['*.example.com'],
      not_before: pastStart,
      not_after: future,
    } as TlsCertificateListItem;
    const exactCert = {
      id: 2,
      dns_names: ['api.example.com'],
      not_before: pastStart,
      not_after: soon,
    } as TlsCertificateListItem;

    expect(getCertificateMatch(wildcardCert, 'api.example.com')).toBe(
      'wildcard',
    );
    expect(
      findMatchingCertificate([wildcardCert, exactCert], 'api.example.com')?.id,
    ).toBe(2);
  });

  it('normalizes proxy route sections and summarizes domains and upstreams', () => {
    const t = (key: string, values?: Record<string, string | number>) =>
      values?.id ? `${key}:${values.id}` : key;

    expect(getProxyRouteConfigSection('waf')).toBe('waf');
    expect(getProxyRouteConfigSection('timeouts')).toBe('timeouts');
    expect(getProxyRouteConfigSection('invalid')).toBe('domains');

    const route = {
      upstream_type: 'tunnel',
      tunnel_target_protocol: 'https',
      tunnel_target_addr: '127.0.0.1:8443',
      zone_domains: [
        { id: 1, zone_id: 1, domain: 'a.example.com', cert_id: null },
        { id: 2, zone_id: 1, domain: 'b.example.com', cert_id: null },
      ],
    } as unknown as ProxyRouteItem;

    expect(getRouteDomainsLabel(route, t)).toBe('a.example.com, b.example.com');
    expect(getUpstreamSummary(route, t)).toBe(
      'Tunnel → https://127.0.0.1:8443',
    );
  });
});

describe('proxy route origin timeouts', () => {
  const route = {
    id: 42,
    site_name: 'example.com',
    origin_url: 'https://origin.example.com',
    origin_timeouts: { connect_seconds: 5, total_connect_seconds: 10 },
  } as ProxyRouteItem;

  afterEach(() => vi.restoreAllMocks());

  function renderTimeouts() {
    const onRouteUpdate = vi.fn();
    render(
      <NextIntlClientProvider
        locale='zh-CN'
        messages={{ common, proxyRoutes }}
        timeZone='Asia/Shanghai'
      >
        <TimeoutsSection route={route} onRouteUpdate={onRouteUpdate} />
      </NextIntlClientProvider>,
    );
    return onRouteUpdate;
  }

  it('renders Chinese labels and prefills explicit values', () => {
    renderTimeouts();

    expect(screen.getByText('回源超时')).toBeVisible();
    expect(
      document.querySelector<HTMLInputElement>('[name=connect_seconds]')!,
    ).toHaveValue('5');
    expect(
      document.querySelector<HTMLInputElement>('[name=total_connect_seconds]')!,
    ).toHaveValue('10');
    for (const name of ['read_seconds', 'write_seconds', 'idle_seconds']) {
      const field = document.querySelector<HTMLInputElement>(`[name=${name}]`)!;
      expect(field).toHaveValue('');
      expect(field).toHaveAttribute('placeholder', '沿用节点设置');
    }
  });

  it.each(['0', '86401', '1.5'])(
    'rejects invalid seconds (%s)',
    async (value) => {
      const update = vi
        .spyOn(ProxyRouteService, 'update')
        .mockResolvedValue(route);
      renderTimeouts();

      const read = document.querySelector<HTMLInputElement>(
        '[name=read_seconds]',
      )!;
      fireEvent.change(read, { target: { value } });
      fireEvent.click(
        document.querySelector<HTMLButtonElement>(
          'button[form=proxy-route-timeouts-form]',
        )!,
      );

      expect(await screen.findByText(/请输入 1 到/)).toBeVisible();
      expect(read).toHaveAttribute('aria-invalid', 'true');
      expect(update).not.toHaveBeenCalled();
    },
  );

  it('rejects a total connection timeout below the TCP connection timeout', async () => {
    const update = vi
      .spyOn(ProxyRouteService, 'update')
      .mockResolvedValue(route);
    renderTimeouts();

    fireEvent.change(
      document.querySelector<HTMLInputElement>('[name=total_connect_seconds]')!,
      {
        target: { value: '4' },
      },
    );
    fireEvent.click(
      document.querySelector<HTMLButtonElement>(
        'button[form=proxy-route-timeouts-form]',
      )!,
    );

    expect(
      await screen.findByText('总连接超时不能小于 TCP 连接超时。'),
    ).toBeVisible();
    expect(update).not.toHaveBeenCalled();
  });

  it('sends explicit integer seconds and omits blank fields', async () => {
    const origin_timeouts = {
      connect_seconds: 5,
      read_seconds: 86400,
      write_seconds: 1,
    };
    const updated = { ...route, origin_timeouts };
    const update = vi
      .spyOn(ProxyRouteService, 'update')
      .mockResolvedValue(updated);
    const onRouteUpdate = renderTimeouts();

    fireEvent.change(
      document.querySelector<HTMLInputElement>('[name=total_connect_seconds]')!,
      {
        target: { value: '' },
      },
    );
    fireEvent.change(
      document.querySelector<HTMLInputElement>('[name=read_seconds]')!,
      {
        target: { value: '86400' },
      },
    );
    fireEvent.change(
      document.querySelector<HTMLInputElement>('[name=write_seconds]')!,
      {
        target: { value: '1' },
      },
    );
    fireEvent.click(
      document.querySelector<HTMLButtonElement>(
        'button[form=proxy-route-timeouts-form]',
      )!,
    );

    await waitFor(() => expect(onRouteUpdate).toHaveBeenCalledWith(updated));
    expect(update).toHaveBeenCalledExactlyOnceWith(
      route.id,
      expect.objectContaining({ site_name: route.site_name }),
    );
    expect(update.mock.calls[0]?.[1].origin_timeouts).toStrictEqual(
      origin_timeouts,
    );
  });

  it('sends an empty timeout object when all overrides are cleared', async () => {
    const updated = { ...route, origin_timeouts: undefined };
    const update = vi
      .spyOn(ProxyRouteService, 'update')
      .mockResolvedValue(updated);
    const onRouteUpdate = renderTimeouts();

    for (const name of ['connect_seconds', 'total_connect_seconds']) {
      fireEvent.change(
        document.querySelector<HTMLInputElement>(`[name=${name}]`)!,
        { target: { value: '' } },
      );
    }
    fireEvent.click(
      document.querySelector<HTMLButtonElement>(
        'button[form=proxy-route-timeouts-form]',
      )!,
    );

    await waitFor(() => expect(onRouteUpdate).toHaveBeenCalledWith(updated));
    expect(update).toHaveBeenCalledTimes(1);
    expect(update.mock.calls[0]?.[1].origin_timeouts).toStrictEqual({});
  });
});
