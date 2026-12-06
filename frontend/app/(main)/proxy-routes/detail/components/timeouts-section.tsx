'use client';

import { useEffect } from 'react';
import { zodResolver } from '@hookform/resolvers/zod';
import { useTranslations } from 'next-intl';
import { useForm } from 'react-hook-form';
import { z } from 'zod';

import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import type {
  ProxyRouteItem,
  ProxyRouteOriginTimeouts,
} from '@/lib/services/openflare';

import { proxyRouteFormIds } from '../helpers';
import { useRouteSectionSave } from '../hooks/use-route-section-save';
import { SectionShell } from './section-shell';

const timeoutFields = [
  'connect_seconds',
  'total_connect_seconds',
  'read_seconds',
  'write_seconds',
  'idle_seconds',
] as const satisfies ReadonlyArray<keyof ProxyRouteOriginTimeouts>;
const maxTimeoutSeconds = 86400;

type TimeoutValues = Record<(typeof timeoutFields)[number], string>;

function formValues(timeouts?: ProxyRouteOriginTimeouts): TimeoutValues {
  return {
    connect_seconds: timeouts?.connect_seconds?.toString() ?? '',
    total_connect_seconds: timeouts?.total_connect_seconds?.toString() ?? '',
    read_seconds: timeouts?.read_seconds?.toString() ?? '',
    write_seconds: timeouts?.write_seconds?.toString() ?? '',
    idle_seconds: timeouts?.idle_seconds?.toString() ?? '',
  };
}

export function TimeoutsSection({
  route,
  onRouteUpdate,
}: {
  route: ProxyRouteItem;
  onRouteUpdate: (route: ProxyRouteItem) => void;
}) {
  const t = useTranslations('proxyRoutes');
  const { saving, save } = useRouteSectionSave(route, onRouteUpdate);
  const seconds = z
    .string()
    .trim()
    .refine(
      (value) =>
        value === '' ||
        (/^\d+$/.test(value) &&
          Number(value) >= 1 &&
          Number(value) <= maxTimeoutSeconds),
      t('originTimeouts.invalidSeconds', { max: maxTimeoutSeconds }),
    );
  const schema = z
    .object({
      connect_seconds: seconds,
      total_connect_seconds: seconds,
      read_seconds: seconds,
      write_seconds: seconds,
      idle_seconds: seconds,
    })
    .refine(
      ({ connect_seconds, total_connect_seconds }) =>
        !connect_seconds ||
        !total_connect_seconds ||
        Number(total_connect_seconds) >= Number(connect_seconds),
      {
        path: ['total_connect_seconds'],
        message: t('originTimeouts.invalidTotal'),
      },
    );
  const {
    register,
    handleSubmit,
    reset,
    formState: { errors },
  } = useForm<TimeoutValues>({
    resolver: zodResolver(schema),
    defaultValues: formValues(route.origin_timeouts),
  });
  const formId = proxyRouteFormIds.timeouts;

  useEffect(() => {
    reset(formValues(route.origin_timeouts));
  }, [reset, route]);

  return (
    <SectionShell
      title={t('sections.timeouts')}
      description={t('sections.timeoutsDesc')}
      formId={formId}
      saving={saving}
    >
      <form
        id={formId}
        onSubmit={handleSubmit(async (values) => {
          const origin_timeouts: ProxyRouteOriginTimeouts = {};
          for (const name of timeoutFields) {
            if (values[name] !== '')
              origin_timeouts[name] = Number(values[name]);
          }
          await save({ origin_timeouts }, t('originTimeouts.saved'));
        })}
      >
        <FieldGroup className='grid gap-5 md:grid-cols-2'>
          {timeoutFields.map((name) => {
            const id = `${formId}-${name}`;
            const error = errors[name];
            return (
              <Field key={name} data-invalid={!!error} data-disabled={saving}>
                <FieldLabel htmlFor={id}>
                  {t(`originTimeouts.${name}.label`)}
                </FieldLabel>
                <Input
                  id={id}
                  inputMode='numeric'
                  placeholder={t('originTimeouts.inherit')}
                  aria-describedby={`${id}-hint${error ? ` ${id}-error` : ''}`}
                  aria-invalid={!!error}
                  disabled={saving}
                  {...register(name)}
                />
                <FieldDescription id={`${id}-hint`}>
                  {t(`originTimeouts.${name}.hint`)}
                </FieldDescription>
                <FieldError id={`${id}-error`} errors={[error]} />
              </Field>
            );
          })}
        </FieldGroup>
      </form>
    </SectionShell>
  );
}
