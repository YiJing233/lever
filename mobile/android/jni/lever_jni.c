#include <jni.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <pthread.h>
#include <android/log.h>
#include "libLeverCore.h"

#define LOG_TAG "LeverCoreJNI"
#define LOGE(...) __android_log_print(ANDROID_LOG_ERROR, LOG_TAG, __VA_ARGS__)

static JavaVM* g_vm = NULL;
static pthread_mutex_t g_cb_lock = PTHREAD_MUTEX_INITIALIZER;
static jobject g_callback_obj = NULL;
static jmethodID g_mid_secret_get = NULL;
static jmethodID g_mid_secret_set = NULL;
static jmethodID g_mid_secret_del = NULL;
static jmethodID g_mid_event = NULL;
static jmethodID g_mid_discover_hook = NULL;
static jclass g_binary_cls = NULL;
static jmethodID g_mid_binary_ctor = NULL;

static JNIEnv* attach_env(int* did_attach) {
    *did_attach = 0;
    if (!g_vm) return NULL;
    JNIEnv* env = NULL;
    jint status = (*g_vm)->GetEnv(g_vm, (void**)&env, JNI_VERSION_1_6);
    if (status == JNI_OK) {
        return env;
    }
    if (status == JNI_EDETACHED) {
        JavaVMAttachArgs args;
        args.version = JNI_VERSION_1_6;
        args.name = "LeverCoreGo";
        args.group = NULL;
        if ((*g_vm)->AttachCurrentThread(g_vm, &env, &args) == JNI_OK) {
            *did_attach = 1;
            return env;
        }
    }
    return NULL;
}

static void detach_env(int did_attach) {
    if (did_attach && g_vm) {
        (*g_vm)->DetachCurrentThread(g_vm);
    }
}

static char* jni_secret_get(const char* key) {
    if (!key) return NULL;
    pthread_mutex_lock(&g_cb_lock);
    jobject cb = g_callback_obj;
    jmethodID mid = g_mid_secret_get;
    pthread_mutex_unlock(&g_cb_lock);
    if (!cb || !mid) return NULL;

    int attached = 0;
    JNIEnv* env = attach_env(&attached);
    if (!env) return NULL;

    char* result = NULL;
    jstring jkey = (*env)->NewStringUTF(env, key);
    if (jkey) {
        jstring jval = (jstring)(*env)->CallObjectMethod(env, cb, mid, jkey);
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionClear(env);
        } else if (jval) {
            const char* utf = (*env)->GetStringUTFChars(env, jval, NULL);
            if (utf) {
                result = strdup(utf);
                (*env)->ReleaseStringUTFChars(env, jval, utf);
            }
            (*env)->DeleteLocalRef(env, jval);
        }
        (*env)->DeleteLocalRef(env, jkey);
    }
    detach_env(attached);
    return result;
}

static int jni_secret_set(const char* key, const char* val) {
    if (!key || !val) return -1;
    pthread_mutex_lock(&g_cb_lock);
    jobject cb = g_callback_obj;
    jmethodID mid = g_mid_secret_set;
    pthread_mutex_unlock(&g_cb_lock);
    if (!cb || !mid) return -1;

    int attached = 0;
    JNIEnv* env = attach_env(&attached);
    if (!env) return -1;

    int rc = -1;
    jstring jkey = (*env)->NewStringUTF(env, key);
    jstring jval = (*env)->NewStringUTF(env, val);
    if (jkey && jval) {
        jboolean ok = (*env)->CallBooleanMethod(env, cb, mid, jkey, jval);
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionClear(env);
            rc = -1;
        } else {
            rc = ok ? 0 : -1;
        }
    }
    if (jkey) (*env)->DeleteLocalRef(env, jkey);
    if (jval) (*env)->DeleteLocalRef(env, jval);
    detach_env(attached);
    return rc;
}

static int jni_secret_del(const char* key) {
    if (!key) return -1;
    pthread_mutex_lock(&g_cb_lock);
    jobject cb = g_callback_obj;
    jmethodID mid = g_mid_secret_del;
    pthread_mutex_unlock(&g_cb_lock);
    if (!cb || !mid) return -1;

    int attached = 0;
    JNIEnv* env = attach_env(&attached);
    if (!env) return -1;

    int rc = -1;
    jstring jkey = (*env)->NewStringUTF(env, key);
    if (jkey) {
        jboolean ok = (*env)->CallBooleanMethod(env, cb, mid, jkey);
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionClear(env);
            rc = -1;
        } else {
            rc = ok ? 0 : -1;
        }
        (*env)->DeleteLocalRef(env, jkey);
    }
    detach_env(attached);
    return rc;
}

static void jni_event_emit(const char* kind, const char* payload) {
    pthread_mutex_lock(&g_cb_lock);
    jobject cb = g_callback_obj;
    jmethodID mid = g_mid_event;
    pthread_mutex_unlock(&g_cb_lock);
    if (!cb || !mid) return;

    int attached = 0;
    JNIEnv* env = attach_env(&attached);
    if (!env) return;

    jstring jkind = (*env)->NewStringUTF(env, kind ? kind : "");
    jstring jpayload = (*env)->NewStringUTF(env, payload ? payload : "");
    if (jkind && jpayload) {
        (*env)->CallVoidMethod(env, cb, mid, jkind, jpayload);
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionClear(env);
        }
    }
    if (jkind) (*env)->DeleteLocalRef(env, jkind);
    if (jpayload) (*env)->DeleteLocalRef(env, jpayload);
    detach_env(attached);
}

static void jni_free_str(char* ptr) {
    if (ptr) free(ptr);
}

static void jni_discover_hook(void) {
    pthread_mutex_lock(&g_cb_lock);
    jobject cb = g_callback_obj;
    jmethodID mid = g_mid_discover_hook;
    pthread_mutex_unlock(&g_cb_lock);
    if (!cb || !mid) return;

    int attached = 0;
    JNIEnv* env = attach_env(&attached);
    if (!env) return;

    (*env)->CallVoidMethod(env, cb, mid);
    if ((*env)->ExceptionCheck(env)) {
        (*env)->ExceptionClear(env);
    }
    detach_env(attached);
}

static jstring take_cstr(JNIEnv* env, char* ptr) {
    if (!ptr) return NULL;
    jstring out = (*env)->NewStringUTF(env, ptr);
    LeverCore_Free(ptr);
    return out;
}

JNIEXPORT jint JNICALL JNI_OnLoad(JavaVM* vm, void* reserved) {
    (void)reserved;
    g_vm = vm;
    JNIEnv* env = NULL;
    if ((*vm)->GetEnv(vm, (void**)&env, JNI_VERSION_1_6) != JNI_OK) {
        return JNI_ERR;
    }
    jclass localCls = (*env)->FindClass(env, "app/lever/mobile/core/NativeBinaryResult");
    if (localCls) {
        g_binary_cls = (jclass)(*env)->NewGlobalRef(env, localCls);
        g_mid_binary_ctor = (*env)->GetMethodID(
            env,
            g_binary_cls,
            "<init>",
            "(ILjava/lang/String;Ljava/lang/String;[B)V"
        );
        (*env)->DeleteLocalRef(env, localCls);
    }
    return JNI_VERSION_1_6;
}

JNIEXPORT void JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeInit(
    JNIEnv* env,
    jobject thiz,
    jobject callback
) {
    (void)thiz;
    if (!callback) return;

    jclass cls = (*env)->GetObjectClass(env, callback);
    jmethodID mGet = (*env)->GetMethodID(env, cls, "onSecretGet", "(Ljava/lang/String;)Ljava/lang/String;");
    jmethodID mSet = (*env)->GetMethodID(env, cls, "onSecretSet", "(Ljava/lang/String;Ljava/lang/String;)Z");
    jmethodID mDel = (*env)->GetMethodID(env, cls, "onSecretDelete", "(Ljava/lang/String;)Z");
    jmethodID mEvt = (*env)->GetMethodID(env, cls, "onEvent", "(Ljava/lang/String;Ljava/lang/String;)V");
    jmethodID mDisc = (*env)->GetMethodID(env, cls, "onDiscoveryHook", "()V");
    (*env)->DeleteLocalRef(env, cls);

    if (!mGet || !mSet || !mDel || !mEvt) {
        LOGE("Failed to resolve LeverCoreNative callback methods");
        return;
    }

    jobject globalCb = (*env)->NewGlobalRef(env, callback);
    pthread_mutex_lock(&g_cb_lock);
    jobject oldCb = g_callback_obj;
    g_callback_obj = globalCb;
    g_mid_secret_get = mGet;
    g_mid_secret_set = mSet;
    g_mid_secret_del = mDel;
    g_mid_event = mEvt;
    g_mid_discover_hook = mDisc;
    pthread_mutex_unlock(&g_cb_lock);

    if (oldCb) {
        (*env)->DeleteGlobalRef(env, oldCb);
    }

    LeverCore_Init(jni_secret_get, jni_secret_set, jni_secret_del, jni_event_emit, jni_free_str);
    if (mDisc) {
        LeverCore_SetDiscoveryHook(jni_discover_hook);
    }
}

JNIEXPORT void JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeSetPlatform(
    JNIEnv* env,
    jobject thiz,
    jstring platform,
    jstring defaultName
) {
    (void)thiz;
    const char* p = platform ? (*env)->GetStringUTFChars(env, platform, NULL) : NULL;
    const char* n = defaultName ? (*env)->GetStringUTFChars(env, defaultName, NULL) : NULL;
    LeverCore_SetPlatform((char*)p, (char*)n);
    if (p) (*env)->ReleaseStringUTFChars(env, platform, p);
    if (n) (*env)->ReleaseStringUTFChars(env, defaultName, n);
}

JNIEXPORT jstring JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeStatus(
    JNIEnv* env,
    jobject thiz
) {
    (void)thiz;
    return take_cstr(env, LeverCore_Status());
}

JNIEXPORT jboolean JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeValidPairLink(
    JNIEnv* env,
    jobject thiz,
    jstring link
) {
    (void)thiz;
    if (!link) return JNI_FALSE;
    const char* c = (*env)->GetStringUTFChars(env, link, NULL);
    int ok = LeverCore_ValidPairLink((char*)c);
    (*env)->ReleaseStringUTFChars(env, link, c);
    return ok == 1 ? JNI_TRUE : JNI_FALSE;
}

JNIEXPORT jstring JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativePair(
    JNIEnv* env,
    jobject thiz,
    jstring link,
    jstring deviceName
) {
    (void)thiz;
    const char* cl = link ? (*env)->GetStringUTFChars(env, link, NULL) : "";
    const char* cn = deviceName ? (*env)->GetStringUTFChars(env, deviceName, NULL) : "";
    char* res = LeverCore_Pair((char*)cl, (char*)cn);
    if (link) (*env)->ReleaseStringUTFChars(env, link, cl);
    if (deviceName) (*env)->ReleaseStringUTFChars(env, deviceName, cn);
    return take_cstr(env, res);
}

JNIEXPORT jstring JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeUnpair(
    JNIEnv* env,
    jobject thiz
) {
    (void)thiz;
    return take_cstr(env, LeverCore_Unpair());
}

JNIEXPORT jstring JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeRequest(
    JNIEnv* env,
    jobject thiz,
    jlong reqId,
    jstring method,
    jstring path,
    jstring body
) {
    (void)thiz;
    const char* cm = method ? (*env)->GetStringUTFChars(env, method, NULL) : "GET";
    const char* cp = path ? (*env)->GetStringUTFChars(env, path, NULL) : "";
    const char* cb = body ? (*env)->GetStringUTFChars(env, body, NULL) : "";
    char* res = LeverCore_Request((uint64_t)reqId, (char*)cm, (char*)cp, (char*)cb);
    if (method) (*env)->ReleaseStringUTFChars(env, method, cm);
    if (path) (*env)->ReleaseStringUTFChars(env, path, cp);
    if (body) (*env)->ReleaseStringUTFChars(env, body, cb);
    return take_cstr(env, res);
}

JNIEXPORT void JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeCancelRequest(
    JNIEnv* env,
    jobject thiz,
    jlong reqId
) {
    (void)env;
    (void)thiz;
    LeverCore_CancelRequest((uint64_t)reqId);
}

JNIEXPORT jobject JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeFetchBinary(
    JNIEnv* env,
    jobject thiz,
    jlong reqId,
    jstring path
) {
    (void)thiz;
    if (!g_binary_cls || !g_mid_binary_ctor || !path) return NULL;
    const char* cp = (*env)->GetStringUTFChars(env, path, NULL);
    lever_binary_result* res = LeverCore_FetchBinary((uint64_t)reqId, (char*)cp);
    (*env)->ReleaseStringUTFChars(env, path, cp);
    if (!res) return NULL;

    jstring jct = res->content_type ? (*env)->NewStringUTF(env, res->content_type) : NULL;
    jstring jerr = res->error ? (*env)->NewStringUTF(env, res->error) : NULL;
    jbyteArray jbytes = NULL;
    if (res->data && res->length > 0 && res->length <= INT32_MAX) {
        jbytes = (*env)->NewByteArray(env, (jsize)res->length);
        if (jbytes) {
            (*env)->SetByteArrayRegion(env, jbytes, 0, (jsize)res->length, (const jbyte*)res->data);
        }
    }
    jobject obj = (*env)->NewObject(env, g_binary_cls, g_mid_binary_ctor, (jint)res->status, jct, jerr, jbytes);
    if (jct) (*env)->DeleteLocalRef(env, jct);
    if (jerr) (*env)->DeleteLocalRef(env, jerr);
    if (jbytes) (*env)->DeleteLocalRef(env, jbytes);
    LeverCore_FreeBinary(res);
    return obj;
}

JNIEXPORT jstring JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeWatch(
    JNIEnv* env,
    jobject thiz,
    jboolean active,
    jlong gen
) {
    (void)thiz;
    return take_cstr(env, LeverCore_Watch(active ? 1 : 0, (uint64_t)gen));
}

JNIEXPORT void JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeWatchChat(
    JNIEnv* env,
    jobject thiz,
    jstring nodeId,
    jstring chatId,
    jstring after
) {
    (void)thiz;
    const char* cn = nodeId ? (*env)->GetStringUTFChars(env, nodeId, NULL) : "";
    const char* cc = chatId ? (*env)->GetStringUTFChars(env, chatId, NULL) : "";
    const char* ca = after ? (*env)->GetStringUTFChars(env, after, NULL) : "";
    LeverCore_WatchChat((char*)cn, (char*)cc, (char*)ca);
    if (nodeId) (*env)->ReleaseStringUTFChars(env, nodeId, cn);
    if (chatId) (*env)->ReleaseStringUTFChars(env, chatId, cc);
    if (after) (*env)->ReleaseStringUTFChars(env, after, ca);
}

JNIEXPORT void JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeSetLANAvailable(
    JNIEnv* env,
    jobject thiz,
    jboolean available
) {
    (void)env;
    (void)thiz;
    LeverCore_SetLANAvailable(available ? 1 : 0);
}

JNIEXPORT void JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeNetworkChanged(
    JNIEnv* env,
    jobject thiz
) {
    (void)env;
    (void)thiz;
    LeverCore_NetworkChanged();
}

JNIEXPORT void JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativePrepareReconnect(
    JNIEnv* env,
    jobject thiz,
    jboolean forceRestart
) {
    (void)env;
    (void)thiz;
    LeverCore_PrepareReconnect(forceRestart ? 1 : 0);
}

JNIEXPORT jstring JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeRegisterPushToken(
    JNIEnv* env,
    jobject thiz,
    jstring token
) {
    (void)thiz;
    const char* ct = token ? (*env)->GetStringUTFChars(env, token, NULL) : "";
    char* res = LeverCore_RegisterPushToken((char*)ct);
    if (token) (*env)->ReleaseStringUTFChars(env, token, ct);
    return take_cstr(env, res);
}

JNIEXPORT jstring JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeDisablePush(
    JNIEnv* env,
    jobject thiz
) {
    (void)thiz;
    return take_cstr(env, LeverCore_DisablePush());
}

JNIEXPORT jstring JNICALL Java_app_lever_mobile_core_LeverCoreNative_nativeOpenPush(
    JNIEnv* env,
    jobject thiz,
    jstring payload
) {
    (void)thiz;
    const char* cp = payload ? (*env)->GetStringUTFChars(env, payload, NULL) : "";
    char* res = LeverCore_OpenPush((char*)cp);
    if (payload) (*env)->ReleaseStringUTFChars(env, payload, cp);
    return take_cstr(env, res);
}
