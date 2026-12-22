import type { QueryClient } from '@tanstack/svelte-query';
import type { components } from '#lib/api/schema.js';
import { APIClientError, apiClient, toAPIClientError, toNetworkError } from '#lib/api/client.ts';

export type PayeeResponse = components['schemas']['PayeeResponse'];
export type PayeesResponse = components['schemas']['PayeesResponse'];
export type PayeeRequest = components['schemas']['PayeeRequest'];
export type PayeeLifecycleRequest = components['schemas']['PayeeLifecycleRequest'];
export type PayeeDirectoryResponse = components['schemas']['PayeeDirectoryResponse'];
export type PayeeDirectoryRow = PayeeDirectoryResponse['payees'][number];
export type PayeeDirectoryStatus = PayeeDirectoryRow['status'] | 'all';

export const payeesQueryKey = ['api', 'payees'] as const;
export const payeeDirectoryQueryKey = ['api', 'payee-directory'] as const;
/**
 * Typed, recent and import-review payee suggestions. Their order follows use, which any
 * transaction write can change, so the shell refreshes them after every
 * write (#182 review).
 */
export const payeeSuggestionsQueryKey = [...payeesQueryKey, 'suggestions'] as const;

/** Import review's lookup of one statement name, ranked by use like the rest. */
export function importPayeeLookupQueryKey(normalizedName: string) {
  return [...payeeSuggestionsQueryKey, 'import-name', normalizedName] as const;
}

/**
 * Whether a successful write should refresh payee suggestions: any write can
 * change use, except creating a payee. Its callers refresh their own lookups
 * once they have placed the new payee; import review waits until the group
 * it resolved has left, so that name is not checked again (PR 112), and a
 * second refresh from the shell would cancel the first and check twice.
 */
export function refreshesPayeeSuggestions(method: string, path: string): boolean {
  return !(method === 'POST' && path === '/api/v1/payees');
}

/**
 * Refreshes payee suggestions after a write. A lookup still in flight saw
 * the use before that write; TanStack Query hands a pending first fetch to
 * the invalidation instead of starting a new one, so left alone the older
 * answer would land afterwards and stay fresh. It is cancelled first, as
 * `refreshImportRules` does (#182 review; the shell-wide fix is #119).
 */
export async function refreshPayeeSuggestions(queryClient: Pick<QueryClient, 'cancelQueries' | 'invalidateQueries'>): Promise<void> {
  await queryClient.cancelQueries({ queryKey: payeeSuggestionsQueryKey });
  void queryClient.invalidateQueries({ queryKey: payeeSuggestionsQueryKey });
}

export function payeeDirectoryQueryOptions(status: PayeeDirectoryStatus, q: string, cursor?: string) {
  return {
    queryKey: [...payeeDirectoryQueryKey, { status, q, cursor }] as const,
    queryFn: async ({ signal }: { signal: AbortSignal }): Promise<PayeeDirectoryResponse> => {
      try {
        const { data, error, response } = await apiClient.GET('/api/v1/payees/directory', {
          params: { query: { status, q: q || undefined, cursor } },
          signal
        });
        if (data !== undefined) return data;
        throw toAPIClientError(response, error);
      } catch (error) {
        if (error instanceof APIClientError) throw error;
        throw toNetworkError(error);
      }
    }
  };
}

export function payeesQueryOptions(options: { includeArchived?: boolean; q?: string } = {}) {
  return {
    queryKey: [...payeesQueryKey, options] as const,
    queryFn: () => getPayees(options),
    staleTime: 10_000
  };
}

export function payeeQueryOptions(payeeID: number | undefined) {
  return {
    queryKey: [...payeesQueryKey, 'one', payeeID] as const,
    queryFn: () => getPayee(payeeID!),
    enabled: payeeID !== undefined,
    staleTime: 10_000
  };
}

export async function getPayees(options: { includeArchived?: boolean; q?: string } = {}): Promise<PayeesResponse> {
  try {
    const { data, error, response } = await apiClient.GET('/api/v1/payees', {
      params: {
        query: {
          include_archived: options.includeArchived || undefined,
          q: options.q || undefined
        }
      }
    });

    if (data !== undefined) {
      return data;
    }

    throw toAPIClientError(response, error);
  } catch (error) {
    if (error instanceof APIClientError) {
      throw error;
    }

    throw toNetworkError(error);
  }
}

export async function getPayee(payeeID: number): Promise<PayeeResponse> {
  try {
    const { data, error, response } = await apiClient.GET('/api/v1/payees/{payee_id}', {
      params: {
        path: {
          payee_id: payeeID
        }
      }
    });

    if (data !== undefined) {
      return data;
    }

    throw toAPIClientError(response, error);
  } catch (error) {
    if (error instanceof APIClientError) {
      throw error;
    }

    throw toNetworkError(error);
  }
}

export async function createPayee(input: PayeeRequest, csrfToken: string): Promise<PayeeResponse> {
  try {
    const { data, error, response } = await apiClient.POST('/api/v1/payees', {
      params: {
        header: {
          'X-CSRF-Token': csrfToken
        }
      },
      body: input
    });

    if (data !== undefined) {
      return data;
    }

    throw toAPIClientError(response, error);
  } catch (error) {
    if (error instanceof APIClientError) {
      throw error;
    }

    throw toNetworkError(error);
  }
}

export async function updatePayee(payeeID: number, input: PayeeRequest, csrfToken: string): Promise<PayeeResponse> {
  try {
    const { data, error, response } = await apiClient.PATCH('/api/v1/payees/{payee_id}', {
      params: {
        path: {
          payee_id: payeeID
        },
        header: {
          'X-CSRF-Token': csrfToken
        }
      },
      body: input
    });

    if (data !== undefined) {
      return data;
    }

    throw toAPIClientError(response, error);
  } catch (error) {
    if (error instanceof APIClientError) {
      throw error;
    }

    throw toNetworkError(error);
  }
}

export async function archivePayee(payeeID: number, csrfToken: string, input: PayeeLifecycleRequest = {}): Promise<PayeeResponse> {
  return payeeLifecycleMutation('/api/v1/payees/{payee_id}/archive', payeeID, csrfToken, input);
}

export async function restorePayee(payeeID: number, csrfToken: string, input: PayeeLifecycleRequest = {}): Promise<PayeeResponse> {
  return payeeLifecycleMutation('/api/v1/payees/{payee_id}/restore', payeeID, csrfToken, input);
}

async function payeeLifecycleMutation(
  path: '/api/v1/payees/{payee_id}/archive' | '/api/v1/payees/{payee_id}/restore',
  payeeID: number,
  csrfToken: string,
  input: PayeeLifecycleRequest
): Promise<PayeeResponse> {
  try {
    const { data, error, response } = await apiClient.POST(path, {
      params: {
        path: {
          payee_id: payeeID
        },
        header: {
          'X-CSRF-Token': csrfToken
        }
      },
      body: input
    });

    if (data !== undefined) {
      return data;
    }

    throw toAPIClientError(response, error);
  } catch (error) {
    if (error instanceof APIClientError) {
      throw error;
    }

    throw toNetworkError(error);
  }
}

export type PayeeSuggestion = components['schemas']['PayeeSuggestion'];

export function payeeSuggestionsQueryOptions(q: string) {
  return {
    queryKey: [...payeeSuggestionsQueryKey, 'q', q] as const,
    enabled: q !== '',
    retry: false,
    networkMode: 'always' as const,
    gcTime: 30_000,
    queryFn: async ({ signal }: { signal: AbortSignal }) => {
      try {
        const { data, error, response } = await apiClient.GET('/api/v1/payees/suggestions', {
          params: { query: { q } },
          signal
        });
        if (data !== undefined) return { q, payees: data.payees };
        throw toAPIClientError(response, error);
      } catch (error) {
        if (error instanceof APIClientError) throw error;
        throw toNetworkError(error);
      }
    }
  };
}

/**
 * The payees used most in the last 365 days, which an empty payee field
 * offers (https://github.com/Rekenraam/rekenraam/issues/182). The key sits
 * under the suggestions key, so the shell's refresh after a write reaches it,
 * and apart from the typed suggestions' keys, which carry the typed text.
 */
export function recentPayeesQueryOptions(enabled: boolean) {
  return {
    queryKey: [...payeeSuggestionsQueryKey, 'recent'] as const,
    enabled,
    retry: false,
    networkMode: 'always' as const,
    gcTime: 30_000,
    queryFn: async ({ signal }: { signal: AbortSignal }) => {
      try {
        const { data, error, response } = await apiClient.GET('/api/v1/payees/suggestions', { signal });
        if (data !== undefined) return data.payees;
        throw toAPIClientError(response, error);
      } catch (error) {
        if (error instanceof APIClientError) throw error;
        throw toNetworkError(error);
      }
    }
  };
}

/** The most names one batch lookup accepts (the server's PayeeSuggestionBatchLimit). */
export const PAYEE_SUGGESTION_BATCH_LIMIT = 100;

/**
 * Ranked active-payee matches for each name, from one request
 * (https://github.com/Rekenraam/rekenraam/issues/64). Read-only. The result
 * maps each requested name to its matches.
 */
export async function suggestPayeesBatch(names: string[], signal?: AbortSignal): Promise<Map<string, PayeeSuggestion[]>> {
  try {
    const { data, error, response } = await apiClient.POST('/api/v1/payees/suggestions/batch', {
      body: { names },
      signal
    });
    if (data !== undefined) return new Map(data.results.map((result) => [result.name, result.payees]));
    throw toAPIClientError(response, error);
  } catch (error) {
    if (error instanceof APIClientError) throw error;
    throw toNetworkError(error);
  }
}
