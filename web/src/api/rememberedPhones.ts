import { callApi, type ApiResult, type MotifApiClient } from './client';
import type { RememberedPhone } from './schemas';

/** The phones remembered for the caller (`listMyBluetoothPhones`), most recently used first. */
export async function readRememberedPhones(
  api: MotifApiClient,
  signal: AbortSignal,
): Promise<ApiResult<RememberedPhone[]>> {
  const result = await callApi(() => api.client.GET('/me/bluetooth-phones', { signal }));
  return result.ok ? { ...result, data: result.data.items } : result;
}
