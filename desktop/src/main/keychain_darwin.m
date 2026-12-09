#define NAPI_VERSION 8
#include <node_api.h>
#include <stdlib.h>
#include <string.h>
#import <Foundation/Foundation.h>
#import <Security/Security.h>

typedef struct {
  napi_async_work work;
  napi_deferred deferred;
  char *service;
  char *account;
  OSStatus status;
  uint8_t *secretBytes;
  size_t secretLen;
} KeychainWork;

static void zeroMemory(void *ptr, size_t len) {
  if (ptr == NULL || len == 0) return;
  volatile uint8_t *bytes = (volatile uint8_t *)ptr;
  for (size_t i = 0; i < len; i++) {
    bytes[i] = 0;
  }
}

static char *readUtf8Arg(napi_env env, napi_value value) {
  napi_valuetype type = napi_undefined;
  if (napi_typeof(env, value, &type) != napi_ok || type != napi_string) {
    return NULL;
  }
  size_t len = 0;
  if (napi_get_value_string_utf8(env, value, NULL, 0, &len) != napi_ok) {
    return NULL;
  }
  char *buf = (char *)malloc(len + 1);
  if (buf == NULL) {
    return NULL;
  }
  size_t copied = 0;
  if (napi_get_value_string_utf8(env, value, buf, len + 1, &copied) != napi_ok) {
    free(buf);
    return NULL;
  }
  buf[copied] = '\0';
  return buf;
}

static const char *reasonForStatus(OSStatus status) {
  switch (status) {
    case errSecItemNotFound:
      return "keychainItemMissing";
    case errSecUserCanceled:
    case errSecAuthFailed:
    case errSecInteractionNotAllowed:
      return "needsKeychainApproval";
    default:
      return "keychainUnavailable";
  }
}

static void ExecuteKeychainLookup(napi_env env, void *data) {
  (void)env;
  KeychainWork *work = (KeychainWork *)data;
  @autoreleasepool {
    NSString *service = [NSString stringWithUTF8String:work->service];
    NSString *account = [NSString stringWithUTF8String:work->account];
    if (service == nil || account == nil) {
      work->status = errSecParam;
      return;
    }
    NSDictionary *query = @{
      (__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
      (__bridge id)kSecAttrService: service,
      (__bridge id)kSecAttrAccount: account,
      (__bridge id)kSecReturnData: @YES,
      (__bridge id)kSecMatchLimit: (__bridge id)kSecMatchLimitOne,
    };
    CFTypeRef result = NULL;
    OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)query, &result);
    work->status = status;
    if (status == errSecSuccess && result != NULL &&
        CFGetTypeID(result) == CFDataGetTypeID()) {
      NSData *secretData = (__bridge NSData *)result;
      work->secretLen = secretData.length;
      if (work->secretLen > 0) {
        work->secretBytes = (uint8_t *)malloc(work->secretLen);
        if (work->secretBytes != NULL) {
          memcpy(work->secretBytes, secretData.bytes, work->secretLen);
        } else {
          work->status = errSecAllocate;
          work->secretLen = 0;
        }
      }
    }
    if (result != NULL) {
      CFRelease(result);
    }
  }
}

static void CompleteKeychainLookup(napi_env env, napi_status asyncStatus, void *data) {
  KeychainWork *work = (KeychainWork *)data;
  if (asyncStatus == napi_ok && work->status == errSecSuccess) {
    napi_value secretValue = NULL;
    const char *utf8 = work->secretBytes != NULL ? (const char *)work->secretBytes : "";
    napi_create_string_utf8(env, utf8, work->secretLen, &secretValue);
    napi_resolve_deferred(env, work->deferred, secretValue);
  } else {
    const char *reason =
        asyncStatus == napi_ok ? reasonForStatus(work->status) : "keychainUnavailable";
    char msg[128];
    snprintf(
        msg,
        sizeof(msg),
        "keychain lookup failed (%s, status=%d)",
        reason,
        (int)work->status);
    napi_value codeVal = NULL;
    napi_value msgVal = NULL;
    napi_value errVal = NULL;
    napi_create_string_utf8(env, reason, NAPI_AUTO_LENGTH, &codeVal);
    napi_create_string_utf8(env, msg, NAPI_AUTO_LENGTH, &msgVal);
    napi_create_error(env, codeVal, msgVal, &errVal);
    napi_reject_deferred(env, work->deferred, errVal);
  }

  zeroMemory(work->secretBytes, work->secretLen);
  free(work->secretBytes);
  free(work->service);
  free(work->account);
  napi_delete_async_work(env, work->work);
  free(work);
}

static napi_value GetGenericPassword(napi_env env, napi_callback_info info) {
  size_t argc = 2;
  napi_value argv[2];
  napi_get_cb_info(env, info, &argc, argv, NULL, NULL);

  napi_deferred deferred = NULL;
  napi_value promise = NULL;
  if (napi_create_promise(env, &deferred, &promise) != napi_ok) {
    return NULL;
  }

  char *service = argc >= 1 ? readUtf8Arg(env, argv[0]) : NULL;
  char *account = argc >= 2 ? readUtf8Arg(env, argv[1]) : NULL;
  if (service == NULL || account == NULL || service[0] == '\0' || account[0] == '\0') {
    free(service);
    free(account);
    napi_value codeVal = NULL;
    napi_value msgVal = NULL;
    napi_value errVal = NULL;
    napi_create_string_utf8(env, "keychainItemMissing", NAPI_AUTO_LENGTH, &codeVal);
    napi_create_string_utf8(
        env, "service and account must be non-empty strings", NAPI_AUTO_LENGTH, &msgVal);
    napi_create_error(env, codeVal, msgVal, &errVal);
    napi_reject_deferred(env, deferred, errVal);
    return promise;
  }

  KeychainWork *work = (KeychainWork *)calloc(1, sizeof(KeychainWork));
  if (work == NULL) {
    free(service);
    free(account);
    napi_value codeVal = NULL;
    napi_value msgVal = NULL;
    napi_value errVal = NULL;
    napi_create_string_utf8(env, "keychainUnavailable", NAPI_AUTO_LENGTH, &codeVal);
    napi_create_string_utf8(env, "out of memory", NAPI_AUTO_LENGTH, &msgVal);
    napi_create_error(env, codeVal, msgVal, &errVal);
    napi_reject_deferred(env, deferred, errVal);
    return promise;
  }
  work->deferred = deferred;
  work->service = service;
  work->account = account;

  napi_value workName = NULL;
  napi_create_string_utf8(env, "lever.keychain.getGenericPassword", NAPI_AUTO_LENGTH, &workName);
  if (napi_create_async_work(
          env,
          NULL,
          workName,
          ExecuteKeychainLookup,
          CompleteKeychainLookup,
          work,
          &work->work) != napi_ok ||
      napi_queue_async_work(env, work->work) != napi_ok) {
    if (work->work != NULL) {
      napi_delete_async_work(env, work->work);
    }
    free(work->service);
    free(work->account);
    free(work);
    napi_value codeVal = NULL;
    napi_value msgVal = NULL;
    napi_value errVal = NULL;
    napi_create_string_utf8(env, "keychainUnavailable", NAPI_AUTO_LENGTH, &codeVal);
    napi_create_string_utf8(env, "failed to queue keychain lookup", NAPI_AUTO_LENGTH, &msgVal);
    napi_create_error(env, codeVal, msgVal, &errVal);
    napi_reject_deferred(env, deferred, errVal);
    return promise;
  }

  return promise;
}

static napi_value Init(napi_env env, napi_value exports) {
  napi_value fn = NULL;
  napi_create_function(
      env, "getGenericPassword", NAPI_AUTO_LENGTH, GetGenericPassword, NULL, &fn);
  napi_set_named_property(env, exports, "getGenericPassword", fn);
  return exports;
}

NAPI_MODULE(NODE_GYP_MODULE_NAME, Init)
