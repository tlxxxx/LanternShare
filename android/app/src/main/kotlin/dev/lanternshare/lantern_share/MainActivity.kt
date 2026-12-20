package dev.lanternshare.lantern_share

import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.net.Uri
import com.google.zxing.integration.android.IntentIntegrator
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel

class MainActivity:FlutterActivity(){
    private var pending:MethodChannel.Result?=null
    override fun onCreate(bundle:Bundle?){Core.visible=true;Core.start(this);super.onCreate(bundle)}
    override fun onStart(){super.onStart();Core.visible=true;Core.update()}
    override fun onStop(){Core.visible=false;Core.update();super.onStop()}
    override fun configureFlutterEngine(flutterEngine:FlutterEngine){
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger,"lantern/native").setMethodCallHandler { call,result ->
            try{
                when(call.method){
                    "call"->Core.execute(call.arguments as String){result.success(it)}
                    "folder","files","scan"->{
                        if(pending!=null){result.error("busy","请先完成当前选择",null);return@setMethodCallHandler}
                        pending=result
                        if(call.method!="scan") Core.picker(true)
                        if(call.method=="scan"){
                            IntentIntegrator(this).setDesiredBarcodeFormats(IntentIntegrator.QR_CODE)
                                .setOrientationLocked(false).setBeepEnabled(false)
                                .setPrompt("扫描另一台设备上的灯传二维码").initiateScan()
                        }else{
                            val dir=call.method=="folder"
                            val intent=Intent(if(dir)Intent.ACTION_OPEN_DOCUMENT_TREE else Intent.ACTION_OPEN_DOCUMENT)
                            intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION)
                            if(dir&&call.arguments=="receive")intent.addFlags(Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
                            if(!dir){intent.type="*/*";intent.addCategory(Intent.CATEGORY_OPENABLE);intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE,true)}
                            intent.putExtra(Intent.EXTRA_LOCAL_ONLY,true)
                            startActivityForResult(intent,if(dir)202 else 201)
                        }
                    }
                    "notifications"->{
                        if(Build.VERSION.SDK_INT>=33)requestPermissions(arrayOf("android.permission.POST_NOTIFICATIONS"),300)
                        result.success(null)
                    }
                    "openDownloads"->{
                        val path=call.arguments as? String
                        val view=if(path!=null&&path.startsWith("content://")){
                            val u=Uri.parse(path)
                            Intent(Intent.ACTION_VIEW).setDataAndType(u,contentResolver.getType(u)?:"*/*").addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                        }else Intent(android.app.DownloadManager.ACTION_VIEW_DOWNLOADS)
                        startActivity(view);result.success(null)
                    }
                    "tray"->result.success(null)
                    else->result.notImplemented()
                }
            }catch(e:Exception){pending=null;Core.picker(false);result.error("native",e.localizedMessage,null)}
        }
    }
    override fun onActivityResult(requestCode:Int,resultCode:Int,data:Intent?){
        val result=pending
        if(result==null||requestCode !in listOf(201,202,IntentIntegrator.REQUEST_CODE)){
            super.onActivityResult(requestCode,resultCode,data);return
        }
        pending=null
        Core.picker(false)
        if(requestCode==IntentIntegrator.REQUEST_CODE){
            result.success(IntentIntegrator.parseActivityResult(requestCode,resultCode,data)?.contents);return
        }
        if(resultCode!=RESULT_OK||data==null){result.success(emptyList<String>());return}
        val uris=mutableListOf<Uri>()
        data.data?.let{uris.add(it)}
        data.clipData?.let{clip->for(i in 0 until clip.itemCount)clip.getItemAt(i).uri?.let{uris.add(it)}}
        // The picker supplies a transient grant. Only the confirmed operation
        // may retain a grant across restarts, and only for its lifetime.
        val list=uris.distinct().take(64).map { it.toString() }
        result.success(list)
    }
}
