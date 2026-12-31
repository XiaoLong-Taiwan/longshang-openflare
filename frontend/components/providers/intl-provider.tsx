'use client';

import { useLayoutEffect, useState } from 'react';
import { NextIntlClientProvider } from 'next-intl';
import type { AbstractIntlMessages } from 'next-intl';
import type { ReactNode } from 'react';
import { resolveClientLocale } from '@/i18n/client';
import type { AppLocale } from '@/i18n/config';
import { defaultTimeZone } from '@/i18n/format';

const localeLoaders = {
  en: () => import('@/messages/en.json'),
  'zh-CN': () => import('@/messages/zh-CN.json'),
  ru: () => import('@/messages/ru.json'),
} satisfies Record<AppLocale, () => Promise<{ default: AbstractIntlMessages }>>;

type LoadedLocale = {
  locale: AppLocale;
  messages: AbstractIntlMessages;
};

type Props = {
  locale: AppLocale;
  messages: AbstractIntlMessages;
  children: ReactNode;
};

export function AppIntlProvider({
  locale: ssrLocale,
  messages: ssrMessages,
  children,
}: Props) {
  // Static exports start in the default English locale. Keep hydration aligned
  // with that HTML, then apply an explicit preference before the hydrated UI
  // paints instead of switching languages in a passive effect after paint.
  const [clientLocale, setClientLocale] = useState<LoadedLocale | null>(null);
  const [timeZone, setTimeZone] = useState(defaultTimeZone);

  useLayoutEffect(() => {
    const resolved = resolveClientLocale();
    // Formatting utilities run during the context update's render. Publish
    // its locale first, while the prepaint gate still hides stale markup.
    const browserTimeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    document.documentElement.dataset.timeZone = browserTimeZone;
    setTimeZone(browserTimeZone);
    if (resolved === ssrLocale) return;

    let active = true;
    void localeLoaders[resolved]().then(
      ({ default: messages }) => {
        if (active) setClientLocale({ locale: resolved, messages });
      },
      () => {
        // The bootstrap script presents a localized retry if loading fails.
      },
    );
    return () => {
      active = false;
    };
  }, [ssrLocale]);

  const locale = clientLocale?.locale ?? ssrLocale;

  useLayoutEffect(() => {
    if (locale === resolveClientLocale()) {
      document.documentElement.lang = locale;
      const fallback = document.getElementById('locale-load-fallback');
      if (fallback) fallback.hidden = true;
      document.documentElement.removeAttribute('data-locale-pending');
    }
  }, [locale]);

  return (
    <NextIntlClientProvider
      locale={locale}
      messages={clientLocale?.messages ?? ssrMessages}
      timeZone={timeZone}
    >
      {children}
    </NextIntlClientProvider>
  );
}
