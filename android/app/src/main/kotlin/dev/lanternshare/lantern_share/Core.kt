package dev.lanternshare.lantern_share

import android.app.*
import android.content.*
import android.net.*
import android.net.wifi.WifiManager
import android.os.*
import org.json.JSONObject
import java.io.File
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

object Core {
    init {System.loadLibrary("lantern")}
    @JvmStatic external fun run(input:ByteArray):ByteArray
    private lateinit var docs:Documents
    private lateinit var app:Context
    private lateinit var cm:ConnectivityManager
    private val queue=Executors.newSingleThreadScheduledExecutor()
    private val main=Handler(Looper.getMainLooper())
    @Volatile var visible=false
    @Volatile var started=false
    @Volatile var running=false
    @Volatile var report="待机共享中"
    private var lock:WifiManager.MulticastLock?=null
    private var cpu:PowerManager.WakeLock?=null
    private var renewed=0L
    @Volatile private var picking=false
    @Volatile private var connected=false
    private val pickerTimeout=Runnable{ picking=false; update() }
    fun picker(start:Boolean){
        picking=start
        main.removeCallbacks(pickerTimeout)
        if(start){
            main.postDelayed(pickerTimeout,180000L)
            if(connected && !running && visible) {
                report="选择文件期间保持连接"
                runCatching{app.startForegroundService(Intent(app,ShareService::class.java))}
            }
        }
        update()
    }
    private var lastNet=""
    private val localNetworks=java.util.concurrent.ConcurrentHashMap.newKeySet<Network>()
    private var startupError:String?=null

    @JvmStatic fun dispatch(bytes:ByteArray):ByteArray {
        val result=JSONObject()
        try{result.put("Data",docs.dispatch(JSONObject(String(bytes,Charsets.UTF_8))))}
        catch(e:Exception){result.put("Error",e.localizedMessage?.take(180)?:"本机权限不足")}
        return result.toString().toByteArray()
    }
    private fun invoke(v:JSONObject):JSONObject=JSONObject(String(run(v.toString().toByteArray()),Charsets.UTF_8))
    @Synchronized fun start(context:Context){
        if(started)return
        app=context.applicationContext
        started=true
        docs=Documents(app)
        cm=app.getSystemService(ConnectivityManager::class.java)
        queue.execute {
            runCatching {
                val folder=if(Build.VERSION.SDK_INT>=29)"downloads" else File(app.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS),"灯传").absolutePath
                val result=invoke(JSONObject().put("Dir",File(app.noBackupFilesDir,"lantern").absolutePath).put("Name",Build.MODEL).put("Folder",folder))
                if(result.has("error"))startupError=result.getString("error")
                network()
                cm.registerDefaultNetworkCallback(object:ConnectivityManager.NetworkCallback(){
                    override fun onLost(network:Network){update()}
                    override fun onAvailable(network:Network){update()}
                    override fun onCapabilitiesChanged(network:Network, caps:NetworkCapabilities){update()}
                    override fun onLinkPropertiesChanged(network:Network, props:LinkProperties){update()}
                })
                // A Wi-Fi network without Internet may be available alongside
                // the cellular default. Observe it without changing OS routes.
                val request=NetworkRequest.Builder()
                    .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
                    .addTransportType(NetworkCapabilities.TRANSPORT_ETHERNET)
                    .build()
                runCatching { cm.registerNetworkCallback(request,object:ConnectivityManager.NetworkCallback(){
                    override fun onAvailable(network:Network){localNetworks.add(network);update()}
                    override fun onLost(network:Network){localNetworks.remove(network);update()}
                    override fun onLinkPropertiesChanged(network:Network,props:LinkProperties){update()}
                    override fun onCapabilitiesChanged(network:Network,caps:NetworkCapabilities){update()}
                }) }
            }.onFailure { startupError=it.localizedMessage?:"本机传输引擎无法启动" }
        }
        queue.scheduleWithFixedDelay({runCatching{maintain()}},1,2,TimeUnit.SECONDS)
    }
    private fun network(){
        if(startupError!=null)return
        val n=cm.activeNetwork
        val caps=cm.getNetworkCapabilities(n)
        val cell=caps?.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)==true ||
            (caps?.hasTransport(NetworkCapabilities.TRANSPORT_VPN)==true && !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED))
        fun signature(net: Network?): String {
            val ips=cm.getLinkProperties(net)?.linkAddresses?.mapNotNull{it.address.hostAddress?.substringBefore("%")}?.sorted()?.joinToString(",")?:""
            return "$net@$ips"
        }
        val sig=signature(n)
        val ready=n!=null && caps!=null
        val alt=if((n==null || cell) && caps?.hasTransport(NetworkCapabilities.TRANSPORT_VPN)!=true){
            localNetworks.toList().sortedBy{it.networkHandle}.firstOrNull { candidate ->
                val info=cm.getNetworkCapabilities(candidate)
                info!=null && !info.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) &&
                    !info.hasTransport(NetworkCapabilities.TRANSPORT_VPN) &&
                    cm.getLinkProperties(candidate)?.linkAddresses?.any{it.address is java.net.Inet4Address}==true
            }
        } else null
        val lan=alt?.let { signature(it) }?:""
        val key="$sig/$ready/$lan/$cell/$visible/$picking"
        if(lastNet!=key){
            lastNet=key
            invoke(JSONObject().put("Op","net").put("NetID",sig).put("LocalNet",lan).put("Cell",cell).put("Ready",ready).put("Foreground",visible).put("Picking",picking))
        }
    }
    fun update(){if(started)queue.execute {runCatching{network();maintain()}}}
    fun execute(input:String, callback:(String)->Unit){
        queue.execute {
            val reply=runCatching{
                startupError?.let{error(it)}
                val cmd=JSONObject(input)
                val response=invoke(cmd)
                if(cmd.optString("Op")!="state")maintain()
                response.toString()
            }.getOrElse{JSONObject().put("error",it.localizedMessage?:"引擎忙，请稍后重试").toString()}
            main.post{callback(reply)}
        }
    }
    private fun maintain(){
        if(startupError!=null)return
        network()
        val state=invoke(JSONObject().put("Op","summary")).optJSONObject("data")?:return
        val cfg=state.getJSONObject("Config")
        val mode=cfg.getString("Background")
        val active=state.optInt("Active")
        val waiting=state.optInt("Waiting")
        val standby=mode=="standby"
        connected=state.optInt("Connected")>0
        val keep=standby||mode=="transfer"&&active>0||picking&&connected
        // Acquired in bounded intervals only while actually moving or saving data.
        if(mode!="front" && state.optBoolean("Working") && running) {
            val now=SystemClock.elapsedRealtime()
            if(cpu?.isHeld!=true || now-renewed>=240000L) {
                if(cpu==null)cpu=app.getSystemService(PowerManager::class.java)
                    .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK,"lantern:transfer").apply{setReferenceCounted(false)}
                cpu?.acquire(300000L)
                renewed=now
            }
        }else{cpu?.let{if(it.isHeld)it.release()}}
        if(state.optBoolean("Discovering") && (visible||standby)){
            if(lock==null){
                val wifi=app.getSystemService(WifiManager::class.java)
                lock=wifi.createMulticastLock("lantern:discovery").apply{setReferenceCounted(false);acquire()}
            }
        }else{lock?.let{if(it.isHeld)it.release()};lock=null}
        val title=when{
            state.optBoolean("LargeCell")->"正在使用手机流量传输大文件"
            waiting>0->"$waiting 项请求等待确认"
            active>0->"正在处理 $active 项传输"
            picking&&connected->"选择文件期间保持连接"
            else->"待机共享中"
        }
        val changed=title!=report
        report=title
        val intent=Intent(app,ShareService::class.java)
        if(keep&&visible&&!running){
            runCatching{app.startForegroundService(intent)}
        }else if(!keep&&running){app.stopService(intent)}
        else if(running&&changed){runCatching{app.getSystemService(NotificationManager::class.java).notify(17,ShareService.notice(app))}}
    }
    fun stopSharing(){
        picking=false
        queue.execute {
            runCatching{
                val cfg=invoke(JSONObject().put("Op","state")).getJSONObject("data").getJSONObject("Config")
                cfg.put("Background","front")
                invoke(JSONObject().put("Op","config").put("Config",cfg))
                if(!visible){lastNet="";network()}
                maintain()
            }
        }
    }
}

class ShareService:Service(){
    companion object{
        fun notice(ctx:Context):Notification{
            val launch=PendingIntent.getActivity(ctx,10,Intent(ctx,MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),PendingIntent.FLAG_IMMUTABLE)
            val stop=PendingIntent.getService(ctx,11,Intent(ctx,ShareService::class.java).setAction("stop"),PendingIntent.FLAG_IMMUTABLE)
            return Notification.Builder(ctx,"lantern_transfer")
                .setContentTitle("灯传").setContentText(Core.report)
                .setContentIntent(launch).setOnlyAlertOnce(true).setOngoing(true)
                .setSmallIcon(android.R.drawable.stat_sys_upload)
                .setVisibility(Notification.VISIBILITY_PRIVATE)
                .addAction(Notification.Action.Builder(null,"切到仅前台",stop).build()).build()
        }
    }
    override fun onCreate(){
        super.onCreate()
        getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel("lantern_transfer","设备共享与传输",NotificationManager.IMPORTANCE_LOW))
        startForeground(17,notice(this))
        Core.running=true
    }
    override fun onStartCommand(intent:Intent?,flags:Int,id:Int):Int{
        if(intent?.action=="stop"){Core.stopSharing();stopSelf()}
        return START_NOT_STICKY
    }
    override fun onDestroy(){Core.running=false;super.onDestroy()}
    override fun onBind(intent:Intent?)=null
}
