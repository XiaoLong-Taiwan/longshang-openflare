import { BaseService } from '@/lib/services/core';
import type { AppUpdateStatus, LogDatabaseStatus, SystemStatus } from './types';

export class AdminStatusService extends BaseService {
  protected static readonly basePath = '/api/v1/admin';

  static async getSystemStatus(): Promise<SystemStatus> {
    return this.get<SystemStatus>('/status');
  }

  static async getLogDatabaseStatus(): Promise<LogDatabaseStatus> {
    return this.get<LogDatabaseStatus>('/status/log-database');
  }

  static async getUpdateStatus(): Promise<AppUpdateStatus> {
    return this.get<AppUpdateStatus>('/update');
  }

  // A successful response acknowledges the request. Read /update for the outcome.
  static async applyUpdate(): Promise<void> {
    return this.post<void>('/update/apply');
  }
}
