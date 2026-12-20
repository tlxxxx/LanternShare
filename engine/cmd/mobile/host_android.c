#include <jni.h>
#include <string.h>
#include <stdlib.h>
#include <pthread.h>
#include "_cgo_export.h"

static JavaVM *vm;
static jclass bridge;
static jmethodID callback;
static pthread_mutex_t init = PTHREAD_MUTEX_INITIALIZER;

// Use UTF-8 byte arrays rather than JNI modified UTF-8. File names may
// include supplementary Unicode characters.
static jbyteArray array(JNIEnv *e,const char *s){
    jsize n=(jsize)strlen(s);
    jbyteArray b=(*e)->NewByteArray(e,n);
    if(b)(*e)->SetByteArrayRegion(e,b,0,n,(const jbyte*)s);
    return b;
}
static char *bytes(JNIEnv *e,jbyteArray b){
    if(!b)return NULL;
    jsize n=(*e)->GetArrayLength(e,b);
    char *p=malloc(n+1); if(!p)return NULL;
    (*e)->GetByteArrayRegion(e,b,0,n,(jbyte*)p);p[n]=0;return p;
}
char *lantern_host(const char *body){
    JNIEnv *e=NULL; int detach=0;
    if(!vm||!callback)return NULL;
    if((*vm)->GetEnv(vm,(void**)&e,JNI_VERSION_1_6)!=JNI_OK){
        if((*vm)->AttachCurrentThread(vm,&e,NULL)!=JNI_OK)return NULL;
        detach=1;
    }
    jbyteArray a=array(e,body);
    jbyteArray b=(*e)->CallStaticObjectMethod(e,bridge,callback,a);
    char *result=NULL;
    if((*e)->ExceptionCheck(e)) (*e)->ExceptionClear(e);
    else result=bytes(e,b);
    if(a)(*e)->DeleteLocalRef(e,a);
    if(b)(*e)->DeleteLocalRef(e,b);
    if(detach)(*vm)->DetachCurrentThread(vm);
    return result;
}
JNIEXPORT jbyteArray JNICALL Java_dev_lanternshare_lantern_1share_Core_run(JNIEnv *e,jclass cls,jbyteArray input){
    pthread_mutex_lock(&init);
    if(!vm){
        (*e)->GetJavaVM(e,&vm);
        bridge=(jclass)(*e)->NewGlobalRef(e,cls);
        callback=(*e)->GetStaticMethodID(e,bridge,"dispatch","([B)[B");
    }
    pthread_mutex_unlock(&init);
    char *msg=bytes(e,input);
    if(!msg)return NULL;
    char *reply=lantern_run(msg);
    free(msg);
    if(!reply)return NULL;
    jbyteArray out=array(e,reply);
    free(reply);
    return out;
}
