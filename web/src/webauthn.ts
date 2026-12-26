// WebAuthn helpers: convert the server's base64url JSON options into the
// ArrayBuffer-based Web API options, run the browser ceremony and serialize
// the resulting credential back to base64url JSON for /api/v1.

import { t } from './i18n'

export type PublicKeyCredentialDescriptorJSON = {
  id: string
  type?: string
  transports?: string[]
}

export type PublicKeyCredentialCreationOptionsJSON = {
  challenge: string
  rp: { id?: string; name: string }
  user: { id: string; name: string; displayName?: string }
  pubKeyCredParams: { type?: string; alg: number }[]
  timeout?: number
  excludeCredentials?: PublicKeyCredentialDescriptorJSON[]
  authenticatorSelection?: AuthenticatorSelectionCriteria
  attestation?: AttestationConveyancePreference
  extensions?: AuthenticationExtensionsClientInputs
}

export type PublicKeyCredentialRequestOptionsJSON = {
  challenge: string
  timeout?: number
  rpId?: string
  allowCredentials?: PublicKeyCredentialDescriptorJSON[]
  userVerification?: UserVerificationRequirement
  extensions?: AuthenticationExtensionsClientInputs
}

export type RegistrationResponseJSON = {
  id: string
  rawId: string
  type: string
  response: {
    clientDataJSON: string
    attestationObject: string
    transports?: string[]
  }
  authenticatorAttachment?: string
  clientExtensionResults: Record<string, unknown>
}

export type AuthenticationResponseJSON = {
  id: string
  rawId: string
  type: string
  response: {
    clientDataJSON: string
    authenticatorData: string
    signature: string
    userHandle: string
  }
  authenticatorAttachment?: string
  clientExtensionResults: Record<string, unknown>
}

export function isWebAuthnSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.PublicKeyCredential !== 'undefined' &&
    typeof navigator !== 'undefined' &&
    !!navigator.credentials &&
    typeof navigator.credentials.create === 'function' &&
    typeof navigator.credentials.get === 'function'
  )
}

export function base64urlToBuffer(value: string): ArrayBuffer {
  const normalized = value.replace(/-/g, '+').replace(/_/g, '/')
  const padded = normalized + '='.repeat((4 - (normalized.length % 4)) % 4)
  const binary = atob(padded)
  const bytes = new Uint8Array(new ArrayBuffer(binary.length))
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i)
  return bytes.buffer
}

export function bufferToBase64url(value: ArrayBuffer | ArrayBufferView | null | undefined): string {
  if (!value) return ''
  const bytes =
    value instanceof ArrayBuffer
      ? new Uint8Array(value)
      : new Uint8Array(value.buffer, value.byteOffset, value.byteLength)
  let binary = ''
  for (let i = 0; i < bytes.length; i += 1) binary += String.fromCharCode(bytes[i])
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
}

export function webauthnErrorMessage(err: unknown): string {
  if (err instanceof Error) {
    if (/[\u4e00-\u9fff]/.test(err.message)) return err.message
    switch (err.name) {
      case 'NotAllowedError':
        return t('操作已取消或验证超时，请重试')
      case 'InvalidStateError':
        return t('该设备上已存在此通行密钥')
      case 'SecurityError':
        return t('当前页面不安全，需要 HTTPS 或 localhost 才能使用通行密钥')
      case 'NotSupportedError':
        return t('当前浏览器或设备不支持通行密钥')
      case 'AbortError':
        return t('通行密钥操作已取消')
      case 'ConstraintError':
        return t('该设备无法满足通行密钥的安全要求')
      case 'UnknownError':
        return t('通行密钥操作失败，请重试')
      default:
        return t('通行密钥操作失败，请重试')
    }
  }
  return t('通行密钥操作失败，请重试')
}

function toDescriptor(json: PublicKeyCredentialDescriptorJSON): PublicKeyCredentialDescriptor {
  const descriptor: PublicKeyCredentialDescriptor = {
    id: base64urlToBuffer(json.id),
    type: (json.type ?? 'public-key') as PublicKeyCredentialType,
  }
  if (json.transports) descriptor.transports = json.transports as AuthenticatorTransport[]
  return descriptor
}

export function prepareCreationOptions(
  json: PublicKeyCredentialCreationOptionsJSON,
): PublicKeyCredentialCreationOptions {
  const publicKey: PublicKeyCredentialCreationOptions = {
    challenge: base64urlToBuffer(json.challenge),
    rp: {
      name: json.rp?.name ?? '',
      ...(json.rp?.id ? { id: json.rp.id } : {}),
    },
    user: {
      id: base64urlToBuffer(json.user.id),
      name: json.user.name,
      displayName: json.user.displayName ?? json.user.name,
    },
    pubKeyCredParams: (json.pubKeyCredParams ?? []).map((param) => ({
      type: (param.type ?? 'public-key') as PublicKeyCredentialType,
      alg: param.alg,
    })),
  }
  if (json.timeout !== undefined) publicKey.timeout = json.timeout
  if (json.excludeCredentials) {
    publicKey.excludeCredentials = json.excludeCredentials.map(toDescriptor)
  }
  if (json.authenticatorSelection) {
    publicKey.authenticatorSelection = json.authenticatorSelection
  }
  if (json.attestation) publicKey.attestation = json.attestation
  if (json.extensions) publicKey.extensions = json.extensions
  return publicKey
}

export function prepareRequestOptions(
  json: PublicKeyCredentialRequestOptionsJSON,
): PublicKeyCredentialRequestOptions {
  const publicKey: PublicKeyCredentialRequestOptions = {
    challenge: base64urlToBuffer(json.challenge),
  }
  if (json.timeout !== undefined) publicKey.timeout = json.timeout
  if (json.rpId) publicKey.rpId = json.rpId
  if (json.allowCredentials) {
    publicKey.allowCredentials = json.allowCredentials.map(toDescriptor)
  }
  if (json.userVerification) publicKey.userVerification = json.userVerification
  if (json.extensions) publicKey.extensions = json.extensions
  return publicKey
}

export function serializeRegistrationCredential(credential: PublicKeyCredential): RegistrationResponseJSON {
  const response = credential.response as AuthenticatorAttestationResponse
  const result: RegistrationResponseJSON = {
    id: credential.id,
    rawId: bufferToBase64url(credential.rawId),
    type: credential.type,
    response: {
      clientDataJSON: bufferToBase64url(response.clientDataJSON),
      attestationObject: bufferToBase64url(response.attestationObject),
    },
    authenticatorAttachment: credential.authenticatorAttachment ?? undefined,
    clientExtensionResults: credential.getClientExtensionResults() as Record<string, unknown>,
  }
  if (typeof response.getTransports === 'function') {
    result.response.transports = response.getTransports()
  }
  return result
}

export function serializeAssertionCredential(credential: PublicKeyCredential): AuthenticationResponseJSON {
  const response = credential.response as AuthenticatorAssertionResponse
  return {
    id: credential.id,
    rawId: bufferToBase64url(credential.rawId),
    type: credential.type,
    response: {
      clientDataJSON: bufferToBase64url(response.clientDataJSON),
      authenticatorData: bufferToBase64url(response.authenticatorData),
      signature: bufferToBase64url(response.signature),
      userHandle: bufferToBase64url(response.userHandle),
    },
    authenticatorAttachment: credential.authenticatorAttachment ?? undefined,
    clientExtensionResults: credential.getClientExtensionResults() as Record<string, unknown>,
  }
}

export async function createPasskey(
  options: PublicKeyCredentialCreationOptionsJSON,
): Promise<RegistrationResponseJSON> {
  if (!isWebAuthnSupported()) {
    throw new Error(t('当前浏览器不支持通行密钥（Passkey）'))
  }
  let credential: Credential | null
  try {
    credential = await navigator.credentials.create({
      publicKey: prepareCreationOptions(options),
    })
  } catch (err) {
    throw new Error(webauthnErrorMessage(err))
  }
  if (!credential || credential.type !== 'public-key') {
    throw new Error(t('未创建通行密钥，请重试'))
  }
  return serializeRegistrationCredential(credential as PublicKeyCredential)
}

export async function getPasskeyAssertion(
  options: PublicKeyCredentialRequestOptionsJSON,
): Promise<AuthenticationResponseJSON> {
  if (!isWebAuthnSupported()) {
    throw new Error(t('当前浏览器不支持通行密钥（Passkey）'))
  }
  let credential: Credential | null
  try {
    credential = await navigator.credentials.get({
      publicKey: prepareRequestOptions(options),
    })
  } catch (err) {
    throw new Error(webauthnErrorMessage(err))
  }
  if (!credential || credential.type !== 'public-key') {
    throw new Error(t('通行密钥验证失败，请重试'))
  }
  return serializeAssertionCredential(credential as PublicKeyCredential)
}
