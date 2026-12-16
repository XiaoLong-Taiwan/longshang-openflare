'use client';

import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { ExternalLink, RefreshCw, Sparkles } from 'lucide-react';
import { toast } from 'sonner';
import { useTranslations } from 'next-intl';

import { ConfirmDialog } from '@/components/common';
import services from '@/lib/services';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { Spinner } from '@/components/ui/spinner';
import { VersionHistoryCard } from './version-history-card';

function InfoRow({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className='flex items-center justify-between gap-4 border-b border-dashed py-2 last:border-b-0'>
      <span className='text-xs text-muted-foreground'>{label}</span>
      <span className='text-right text-xs font-medium text-foreground break-all'>
        {value || '-'}
      </span>
    </div>
  );
}

const UPDATE_CHECK_INTERVAL = 5 * 60 * 1000;
const UPGRADE_POLL_INTERVAL = 3000;
// Allow for the backend's ten-minute upgrade deadline plus time to reconnect.
const UPGRADE_CONFIRM_TIMEOUT = 11 * 60 * 1000;

type UpgradeAttempt = {
  target: string;
  acceptedAt: number;
  state: 'waiting' | 'completed' | 'failed' | 'unconfirmed';
};

function normalizeVersion(version: string) {
  return version.trim().replace(/^v/, '').split('+', 1)[0];
}

export function InfoTab() {
  const t = useTranslations('settings.info');
  const [upgradeDialogOpen, setUpgradeDialogOpen] = useState(false);
  const [attempt, setAttempt] = useState<UpgradeAttempt>();
  const awaitingUpgrade = attempt?.state === 'waiting';
  const unconfirmed = attempt?.state === 'unconfirmed';
  const updateQuery = useQuery({
    queryKey: ['admin', 'update'],
    queryFn: () => services.adminStatus.getUpdateStatus(),
    refetchInterval: (query) => {
      const serverUpgrading =
        query.state.data?.upgrade_in_progress &&
        !(unconfirmed && query.state.status === 'error');
      return awaitingUpgrade || serverUpgrading
        ? UPGRADE_POLL_INTERVAL
        : UPDATE_CHECK_INTERVAL;
    },
    refetchIntervalInBackground: true,
    staleTime: UPDATE_CHECK_INTERVAL,
    refetchOnMount: 'always',
    retry: false,
  });
  const { data: update, dataUpdatedAt, errorUpdatedAt } = updateQuery;
  const upgradeInProgress = update?.upgrade_in_progress;

  // Only a status read after acknowledgement can settle this attempt.
  const targetActive =
    attempt &&
    update &&
    normalizeVersion(update.current_version) ===
      normalizeVersion(attempt.target);
  if (attempt && (awaitingUpgrade || unconfirmed)) {
    const freshStatus =
      dataUpdatedAt > attempt.acceptedAt && !upgradeInProgress;
    if (freshStatus && targetActive) {
      setAttempt({ ...attempt, state: 'completed' });
    } else if (freshStatus && update?.upgrade_error) {
      setAttempt({ ...attempt, state: 'failed' });
    } else if (
      awaitingUpgrade &&
      (!upgradeInProgress || updateQuery.isError) &&
      Math.max(dataUpdatedAt, errorUpdatedAt) - attempt.acceptedAt >=
        UPGRADE_CONFIRM_TIMEOUT
    ) {
      setAttempt({ ...attempt, state: 'unconfirmed' });
    }
  }

  const applyUpdateMutation = useMutation({
    mutationFn: (_target: string) => services.adminStatus.applyUpdate(),
    onSuccess: (_data, target) => {
      setAttempt({ target, acceptedAt: Date.now(), state: 'waiting' });
    },
    onError: async (error: Error) => {
      toast.error(error.message || t('applyUpgradeFailed'));
      await updateQuery.refetch();
    },
  });

  const upgrading =
    awaitingUpgrade ||
    (upgradeInProgress && !(unconfirmed && updateQuery.isError));
  const upgradeError = !upgrading ? update?.upgrade_error : undefined;
  let upgradeStatus: string | undefined;
  if (upgrading) {
    if (updateQuery.isError) {
      upgradeStatus = t('upgradeReconnecting');
    } else if (upgradeInProgress) {
      upgradeStatus = t('upgradeInProgress');
    } else {
      upgradeStatus = t('upgradeAccepted');
    }
  } else if (attempt && targetActive && attempt.state === 'completed') {
    upgradeStatus = t('upgradeCompleted', { version: attempt.target });
  } else if (attempt?.state === 'unconfirmed') {
    upgradeStatus = t('upgradeUnconfirmed', { version: attempt.target });
  }

  let upgradeErrorReason = upgradeError;
  if (upgradeError === 'failed to prepare application update') {
    upgradeErrorReason = t('upgradePrepareFailed');
  } else if (upgradeError === 'failed to replace and restart application') {
    upgradeErrorReason = t('upgradeRestartFailed');
  }
  const upgradeDisabled =
    !update?.can_upgrade ||
    updateQuery.isError ||
    updateQuery.isFetching ||
    upgrading ||
    applyUpdateMutation.isPending;

  return (
    <div className='grid grid-cols-1 gap-4 lg:grid-cols-2'>
      <Card>
        <CardHeader className='border-b border-dashed pb-4'>
          <div className='flex items-start justify-between gap-4'>
            <div className='flex items-center gap-2'>
              <div className='rounded-lg bg-muted p-1.5 text-muted-foreground'>
                <Sparkles className='size-4' />
              </div>
              <div>
                <CardTitle className='text-base font-semibold'>
                  {t('appUpdate')}
                </CardTitle>
                <CardDescription className='text-xs'>
                  {t('appUpdateDesc')}
                </CardDescription>
              </div>
            </div>
            {update?.update_available ? (
              <Badge>{t('newVersionAvailable')}</Badge>
            ) : update ? (
              <Badge variant='secondary'>{t('alreadyLatest')}</Badge>
            ) : null}
          </div>
        </CardHeader>
        <CardContent className='flex flex-col gap-4 pt-4'>
          {upgradeStatus && (
            <p role='status' className='text-xs text-muted-foreground'>
              {upgradeStatus}
            </p>
          )}
          {upgradeErrorReason && (
            <p role='alert' className='text-xs text-destructive'>
              {t('upgradeBackgroundError', { reason: upgradeErrorReason })}
            </p>
          )}
          {updateQuery.isLoading ? (
            <div className='flex min-h-32 items-center justify-center'>
              <Spinner />
            </div>
          ) : updateQuery.isError && !upgrading ? (
            <div className='flex min-h-32 flex-col items-center justify-center gap-3 text-center'>
              <p className='text-xs text-muted-foreground'>
                {updateQuery.error.message || t('cannotGetVersion')}
              </p>
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={() => updateQuery.refetch()}
              >
                <RefreshCw data-icon='inline-start' />
                {t('recheck')}
              </Button>
            </div>
          ) : update ? (
            <>
              <div>
                <InfoRow
                  label={t('currentVersion')}
                  value={update.current_version}
                />
                <InfoRow
                  label={t('latestVersion')}
                  value={update.latest_version}
                />
                {update.build_time && (
                  <InfoRow label={t('buildTime')} value={update.build_time} />
                )}
                <InfoRow label={t('platform')} value={update.platform} />
                <InfoRow
                  label={t('upstreamRepo')}
                  value={update.upstream_repository}
                />
                <InfoRow label={t('releaseAsset')} value={update.asset_name} />
              </div>

              {update.release_notes && (
                <div className='flex flex-col gap-2 rounded-md border border-dashed p-3'>
                  <p className='text-xs font-medium'>{t('releaseNotes')}</p>
                  <p className='max-h-40 overflow-y-auto whitespace-pre-wrap text-xs leading-relaxed text-muted-foreground'>
                    {update.release_notes}
                  </p>
                </div>
              )}

              <div className='flex flex-wrap justify-end gap-2'>
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  onClick={() => updateQuery.refetch()}
                  disabled={updateQuery.isFetching}
                >
                  {updateQuery.isFetching ? (
                    <Spinner data-icon='inline-start' />
                  ) : (
                    <RefreshCw data-icon='inline-start' />
                  )}
                  {t('checkUpdate')}
                </Button>
                {update.release_url && (
                  <Button asChild variant='outline' size='sm'>
                    <a
                      href={update.release_url}
                      target='_blank'
                      rel='noopener noreferrer'
                    >
                      <ExternalLink data-icon='inline-start' />
                      {t('viewRelease')}
                    </a>
                  </Button>
                )}
                <Button
                  type='button'
                  size='sm'
                  data-testid='apply-app-update'
                  disabled={upgradeDisabled}
                  onClick={() => setUpgradeDialogOpen(true)}
                >
                  {(applyUpdateMutation.isPending || upgrading) && (
                    <Spinner aria-hidden='true' data-icon='inline-start' />
                  )}
                  {t('upgradeNow')}
                </Button>
                <ConfirmDialog
                  open={upgradeDialogOpen}
                  onOpenChange={setUpgradeDialogOpen}
                  title={t('upgradeTo', { version: update.latest_version })}
                  description={t('upgradeDesc', { asset: update.asset_name })}
                  cancelLabel={t('cancel')}
                  confirmLabel={t('confirmUpgrade')}
                  tone='default'
                  loading={applyUpdateMutation.isPending}
                  disabled={upgradeDisabled}
                  onConfirm={() => {
                    setUpgradeDialogOpen(false);
                    applyUpdateMutation.mutate(update.latest_version);
                  }}
                />
              </div>

              {!update.can_upgrade &&
                !upgrading &&
                !upgradeError &&
                attempt?.state !== 'unconfirmed' &&
                !applyUpdateMutation.isPending &&
                !updateQuery.isFetching && (
                  <p className='text-xs text-muted-foreground'>
                    {update.current_version === 'dev'
                      ? t('devBuildNoUpgrade')
                      : !update.update_available
                        ? t('noUpgradeNeeded')
                        : update.platform.startsWith('windows/')
                          ? t('platformNotSupported')
                          : t('upgradeUnavailable')}
                  </p>
                )}
            </>
          ) : null}
        </CardContent>
      </Card>
      <VersionHistoryCard />
    </div>
  );
}
