package dev.lanternshare.lantern_share

import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.DocumentsContract as DC
import android.provider.DocumentsContract.Document as Doc
import android.provider.MediaStore
import android.provider.OpenableColumns
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.io.File
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import org.json.JSONArray
import org.json.JSONObject

class Documents(private val app: Context) {
    private val db by lazy {
        app.openOrCreateDatabase("lantern.db",Context.MODE_PRIVATE,null).apply {
            execSQL("CREATE TABLE IF NOT EXISTS local (id INTEGER PRIMARY KEY, state TEXT NOT NULL)")
        }
    }
    private val resolver get() = app.contentResolver

    private fun syncGrants(paths:JSONObject):String {
        val read=Intent.FLAG_GRANT_READ_URI_PERMISSION
        val write=Intent.FLAG_GRANT_WRITE_URI_PERMISSION
        val current=resolver.persistedUriPermissions.associate {
            it.uri.toString() to ((if(it.isReadPermission) read else 0) or (if(it.isWritePermission) write else 0))
        }
        var complete=true
        for(key in paths.keys()){
            val flags=paths.getInt(key) and (read or write)
            val missing=flags and (current[key]?:0).inv()
            if(missing!=0)runCatching{
                resolver.takePersistableUriPermission(Uri.parse(key),missing)
            }.onFailure {complete=false}
        }
        for((key,flags) in current){
            val unused=flags and paths.optInt(key,0).inv()
            if(unused!=0)runCatching{
                resolver.releasePersistableUriPermission(Uri.parse(key),unused)
            }.onFailure {complete=false}
        }
        return if(complete)"OK" else "TEMP"
    }

    private fun transform(text: String, decrypt: Boolean): String {
        val keyStore = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        val keyName = "lantern.device.v1"
        val key = keyStore.getKey(keyName, null) as? SecretKey ?: run {
            check(!decrypt) { "设备凭据已丢失" }
            val g = KeyGenerator.getInstance("AES", "AndroidKeyStore")
            g.init(KeyGenParameterSpec.Builder(keyName, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build())
            g.generateKey()
        }
        val bytes = Base64.decode(text, Base64.DEFAULT)
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        val out: ByteArray
        if (decrypt) {
            cipher.init(Cipher.DECRYPT_MODE, key, GCMParameterSpec(128, bytes.copyOfRange(0,12)))
            out = cipher.doFinal(bytes,12,bytes.size - 12)
        } else {
            cipher.init(Cipher.ENCRYPT_MODE, key)
            out = cipher.iv + cipher.doFinal(bytes)
        }
        return Base64.encodeToString(out, Base64.NO_WRAP)
    }

    private fun treeDoc(tree: Uri) = DC.buildDocumentUriUsingTree(tree, DC.getTreeDocumentId(tree))
    private fun ensureChild(tree: Uri, doc: Uri) {
        val root = treeDoc(tree)
        check(tree.authority == doc.authority && DC.getTreeDocumentId(doc) == DC.getTreeDocumentId(tree))
        if (root != doc) check(DC.isChildDocument(resolver, root, doc)) { "文件位于授权范围之外" }
    }
    private fun metadata(uri: Uri): JSONObject {
        val query = resolver.query(uri,null,null,null,null) ?: error("文件不可访问")
        return query.use {
            check(it.moveToFirst())
            fun col(k: String): String? = it.getColumnIndex(k).takeIf { i -> i>=0 }?.let { i -> it.getString(i) }
            val size = col(OpenableColumns.SIZE)?.toLongOrNull() ?: -1L
            val modified = col(Doc.COLUMN_LAST_MODIFIED) ?: "0"
            val name = col(OpenableColumns.DISPLAY_NAME) ?: error("文件没有名称")
            JSONObject().put("Name",name).put("Size",size).put("Version","$size-$modified")
        }
    }
    private fun children(v: JSONObject): String {
        val root = Uri.parse(v.getString("root"))
        val path = v.getString("path")
        val parent = if(path==".") treeDoc(root) else Uri.parse(path)
        ensureChild(root,parent)
        val dir = DC.buildChildDocumentsUriUsingTree(root,DC.getDocumentId(parent))
        val a = JSONArray()
        val columns = arrayOf(Doc.COLUMN_DOCUMENT_ID,Doc.COLUMN_DISPLAY_NAME,Doc.COLUMN_MIME_TYPE,Doc.COLUMN_SIZE,Doc.COLUMN_LAST_MODIFIED)
        (resolver.query(dir,columns,null,null,null) ?: error("无权读取文件夹")).use { c ->
            while(c.moveToNext()){
                val folder = c.getString(2)==Doc.MIME_TYPE_DIR
                if(!folder && c.isNull(3)) continue
                val size = if(folder) 0L else c.getLong(3)
                val file = DC.buildDocumentUriUsingTree(root,c.getString(0))
                if(file == parent) continue
                val modified = if(c.isNull(4)) 0L else c.getLong(4)
                a.put(JSONObject().put("Name",c.getString(1)).put("Dir",folder).put("Size",size)
                    .put("Path",file.toString()).put("Version","$size-$modified"))
                check(a.length()<=2000) { "请选择更小的目录" }
            }
        }
        return a.toString()
    }
    @Synchronized
    private fun reserve(root: String, original: String, media: Boolean): Uri {
        val extension = original.substringAfterLast('.', "").lowercase(java.util.Locale.ROOT)
        val mime = android.webkit.MimeTypeMap.getSingleton().getMimeTypeFromExtension(extension)
            ?: "application/octet-stream"
        if(!media || Build.VERSION.SDK_INT < 29) {
            return DC.createDocument(resolver,treeDoc(Uri.parse(root)),mime,original)
                ?: error("无法在所选目录中创建文件")
        }
        val collection = MediaStore.Downloads.EXTERNAL_CONTENT_URI
        val folder = "Download/灯传/"
        val used = mutableSetOf<String>()
        resolver.query(collection, arrayOf(MediaStore.MediaColumns.DISPLAY_NAME),
            MediaStore.MediaColumns.RELATIVE_PATH+"=?",arrayOf(folder),null)?.use { cursor ->
            while(cursor.moveToNext()) cursor.getString(0)?.let{used.add(it.lowercase(java.util.Locale.ROOT))}
        }
        // Some MediaStore versions append a number *after* an unknown extension.
        // Reserve an available display name first and still rely on exclusive insert.
        val split = original.lastIndexOf('.').takeIf{it > 0} ?: original.length
        var name = original
        var i=0
        while(used.contains(name.lowercase(java.util.Locale.ROOT))){
            check(++i<10000){"同名文件过多"}
            name=original.substring(0,split)+" ($i)"+original.substring(split)
        }
        val cv = ContentValues().apply{
            put(MediaStore.MediaColumns.DISPLAY_NAME,name)
            put(MediaStore.MediaColumns.MIME_TYPE,mime)
            put(MediaStore.MediaColumns.RELATIVE_PATH,folder)
            put(MediaStore.MediaColumns.IS_PENDING,1)
        }
        return resolver.insert(collection,cv) ?: error("无法创建文件")
    }
    private fun commit(v: JSONObject): String {
        val source = File(v.getString("path"))
        check(source.canonicalFile.parentFile == File(app.noBackupFilesDir,"lantern/partial").canonicalFile)
        check(source.length()==v.getLong("size"))
        val root = v.getString("root")
        val media = root=="downloads" && Build.VERSION.SDK_INT>=29
        val name = v.getString("name")
        val uri = reserve(root,name,media)
        try {
            (resolver.openOutputStream(uri,"w") ?: error("无法打开保存位置")).use { out ->
                source.inputStream().use { input -> check(input.copyTo(out,256*1024)==source.length()) }
            }
            if(media && Build.VERSION.SDK_INT>=29){
                val cv = ContentValues().apply{put(MediaStore.MediaColumns.IS_PENDING,0)}
                check(resolver.update(uri,cv,null,null)>0)
            }
            return uri.toString()
        }catch(e: Exception){
            runCatching { if(media)resolver.delete(uri,null,null) else DC.deleteDocument(resolver,uri) }
            throw e
        }
    }

    fun dispatch(v: JSONObject): String {
        val p=Uri.parse(v.optString("path"))
        return when(val op=v.getString("op")){
            "grants" -> syncGrants(v.getJSONObject("paths"))
            "dbRead" -> db.rawQuery("SELECT state FROM local WHERE id=?", arrayOf(v.getString("id"))).use {
                if(it.moveToFirst())it.getString(0) else ""
            }
            "dbWrite" -> {
                db.execSQL("INSERT OR REPLACE INTO local (id,state) VALUES (?,?)",arrayOf(v.getInt("id"),v.getString("value")))
                "OK"
            }
            "seal","unseal" -> transform(v.getString("data"),op=="unseal")
            "folder" -> metadata(treeDoc(p)).getString("Name")
            "source" -> metadata(p).toString()
            "children" -> children(v)
            "open" -> {
                val root=v.optString("root")
                if(root.isNotEmpty())ensureChild(Uri.parse(root),p)
                check(metadata(p).getString("Version")==v.getString("version")){"源文件已改变"}
                (resolver.openFileDescriptor(p,"r") ?: error("无法读取")).detachFd().toString()
            }
            "commit" -> commit(v)
            else -> error("未知操作")
        }
    }
}
