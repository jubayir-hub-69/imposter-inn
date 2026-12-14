import {
  requestWalletChallenge,
  verifyWalletSignature,
  type WalletVerifyPayload,
  type WalletVerifyResult,
} from './api';

export interface AdenaResponse<T = unknown> {
  code?: number;
  status: 'success' | 'failure' | string;
  type?: string;
  message?: string;
  data?: T;
}

export interface AdenaAccountData {
  accountNumber: string;
  address: string;
  coins: string;
  chainId: string;
  sequence: string;
  status: string;
  publicKey: {
    '@type': string;
    value: string;
  } | null;
}

export interface AdenaSignArbitraryData {
  signed: Record<string, unknown>;
  signature: {
    pubKey: {
      typeUrl: string;
      value: string;
    };
    signature: string;
  };
}

export interface AdenaSignTxData {
  encodedTransaction: string;
}

export interface AdenaProvider {
  version?: string;
  AddEstablish: (name: string, chainIds?: string | string[]) => Promise<AdenaResponse>;
  GetAccount: () => Promise<AdenaResponse<AdenaAccountData>>;
  GetNetwork?: () => Promise<AdenaResponse<{ chainId?: string; networkName?: string }>>;
  SignArbitrary?: (params: {
    signer: string;
    data: string;
    purpose: string;
  }) => Promise<AdenaResponse<AdenaSignArbitraryData>>;
  SignTx?: (params: {
    messages: Array<{ type: string; value: Record<string, unknown> }>;
    memo?: string;
  }) => Promise<AdenaResponse<AdenaSignTxData>>;
  On?: (eventName: 'changedAccount' | 'changedNetwork', callback: (detail: string) => void) => boolean;
}

declare global {
  interface Window {
    adena?: AdenaProvider;
  }
}

export function isAdenaInstalled(): boolean {
  return typeof window !== 'undefined' && typeof window.adena === 'object' && window.adena !== null;
}

export function shortGnoAddress(addr: string): string {
  const clean = (addr || '').trim();
  if (clean.length <= 14) return clean;
  return `${clean.slice(0, 8)}...${clean.slice(-4)}`;
}

export function subscribeAdenaAccountChange(callback: (nextAddress: string) => void): boolean {
  if (!isAdenaInstalled() || typeof window.adena?.On !== 'function') {
    return false;
  }
  try {
    return Boolean(window.adena.On('changedAccount', callback));
  } catch {
    return false;
  }
}

export interface AdenaSignInResult {
  ok: boolean;
  notInstalled?: boolean;
  walletAddress?: string;
  verifyResult?: WalletVerifyResult;
  error?: string;
}

/**
 * Connects Gno.land's native Adena browser wallet (`window.adena`), requests a
 * server-issued single-use challenge nonce, prompts a cryptographic signature
 * (`SignArbitrary` primary, offline `SignTx` fallback for older Adena builds),
 * and verifies it on the server to bind the authenticated `g1...` identity to
 * the existing `imposter_inn_sid` HttpOnly session cookie.
 */
export async function connectAndSignInWithAdena(): Promise<AdenaSignInResult> {
  if (!isAdenaInstalled() || !window.adena) {
    return {
      ok: false,
      notInstalled: true,
      error: 'Adena wallet extension was not detected. Install Adena at adena.app to sign in.',
    };
  }

  const adena = window.adena;

  try {
    const establish = await adena.AddEstablish('Imposter Inn');
    const establishOk =
      establish &&
      (establish.status === 'success' ||
        establish.type === 'CONNECTION_SUCCESS' ||
        establish.type === 'ALREADY_CONNECTED');
    if (!establishOk) {
      return {
        ok: false,
        error: establish?.message || 'Adena connection request was rejected.',
      };
    }

    const acctRes = await adena.GetAccount();
    const acct = acctRes?.data;
    if (!acctRes || acctRes.status !== 'success' || !acct?.address) {
      return {
        ok: false,
        error: acctRes?.message || 'Could not read active Gno.land account from Adena.',
      };
    }

    const address = acct.address.trim();
    const challenge = await requestWalletChallenge(address);
    if (!challenge.ok || !challenge.nonce || !challenge.message || !challenge.purpose) {
      return {
        ok: false,
        error: challenge.error || 'Could not obtain sign-in challenge from server.',
      };
    }

    let payload: WalletVerifyPayload;

    if (typeof adena.SignArbitrary === 'function') {
      const signRes = await adena.SignArbitrary({
        signer: address,
        data: challenge.message,
        purpose: challenge.purpose,
      });
      if (
        !signRes ||
        signRes.status !== 'success' ||
        !signRes.data?.signed ||
        !signRes.data?.signature?.signature ||
        !signRes.data?.signature?.pubKey?.value
      ) {
        return {
          ok: false,
          error: signRes?.message || 'Adena signature request was cancelled or rejected.',
        };
      }
      payload = {
        nonce: challenge.nonce,
        address,
        mode: 'arbitrary',
        signed: signRes.data.signed,
        signature: signRes.data.signature,
      };
    } else if (typeof adena.SignTx === 'function') {
      // Fallback for older Adena builds without SignArbitrary: offline zero-value self-send, never broadcast.
      const signTxRes = await adena.SignTx({
        messages: [
          {
            type: '/bank.MsgSend',
            value: {
              from_address: address,
              to_address: address,
              amount: '',
            },
          },
        ],
        memo: challenge.message,
      });
      if (!signTxRes || signTxRes.status !== 'success' || !signTxRes.data?.encodedTransaction) {
        return {
          ok: false,
          error: signTxRes?.message || 'Adena sign request was cancelled or rejected.',
        };
      }
      payload = {
        nonce: challenge.nonce,
        address,
        mode: 'tx',
        encodedTransaction: signTxRes.data.encodedTransaction,
        chainId: acct.chainId || challenge.chainId || 'onyx-1',
        accountNumber: acct.accountNumber || '0',
        sequence: acct.sequence || '0',
      };
    } else {
      return {
        ok: false,
        error: 'Your Adena extension version does not expose message signing. Please update Adena.',
      };
    }

    const verified = await verifyWalletSignature(payload);
    if (!verified.ok || !verified.authenticated || !verified.walletAddress) {
      return {
        ok: false,
        error: verified.error || 'Server rejected wallet signature.',
      };
    }

    return {
      ok: true,
      walletAddress: verified.walletAddress,
      verifyResult: verified,
    };
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : 'Adena wallet sign-in failed.',
    };
  }
}
