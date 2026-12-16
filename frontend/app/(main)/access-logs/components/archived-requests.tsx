'use client';

import { useQuery } from '@tanstack/react-query';
import { useTranslations } from 'next-intl';
import { ErrorInline, LoadingStateWithBorder } from '@/components/common';
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from '@/components/ui/card';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {
  AccessLogService,
  type AccessLogOverview,
} from '@/lib/services/openflare';
import { formatBytes, formatCompactNumber } from '@/lib/utils/metrics';

export function ArchivedRequests() {
  const t = useTranslations('accessLogs');
  const query = useQuery({
    queryKey: ['openflare', 'access-logs', 'archive'],
    queryFn: () => AccessLogService.getOverview({ hours: 720 }),
  });
  if (query.isPending)
    return <LoadingStateWithBorder title={t('loadingTitle')} />;
  if (query.isError)
    return (
      <ErrorInline
        message={query.error.message}
        onRetry={() => void query.refetch()}
      />
    );
  const days = query.data.archived_days;
  return days?.length ? <ArchivedRequestsTable days={days} /> : null;
}

function ArchivedRequestsTable({
  days,
}: {
  days: NonNullable<AccessLogOverview['archived_days']>;
}) {
  const t = useTranslations('accessLogs.overview');
  const uiText = useTranslations('runtime');
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('archive.title')}</CardTitle>
        <CardDescription>{t('archive.description')}</CardDescription>
      </CardHeader>
      <CardContent>
        <Table aria-label={t('archive.title')}>
          <TableHeader>
            <TableRow>
              <TableHead>{t('archive.date')}</TableHead>
              <TableHead className='text-right'>{t('requests')}</TableHead>
              <TableHead className='text-right'>
                {t('archive.uniqueIPs')}
              </TableHead>
              <TableHead className='text-right'>
                {uiText('ui_bandwidthServed')}
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {days.map((day) => (
              <TableRow key={day.day_start}>
                <TableCell>
                  <time dateTime={day.day_start}>
                    {day.day_start.slice(0, 10)}
                  </time>
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {formatCompactNumber(day.request_count)}
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {formatCompactNumber(day.unique_ip_count)}
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {formatBytes(day.bytes_sent)}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </CardContent>
    </Card>
  );
}
