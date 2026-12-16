package org.dialogo;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.DialogInterface;
import android.content.Intent;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.webkit.DownloadListener;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Toast;
import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;

/** Una ventana con la página que sirve el programa. */
public class Principal extends Activity {
    private WebView web;
    private String cargada;
    private final Handler reloj = new Handler();
    private static final int SUBIR = 10, GUARDAR = 11;
    private ValueCallback<Uri[]> subida; // archivos que se están eligiendo para el ordenador compartido
    private String guardar;

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        web = new WebView(this);
        web.setBackgroundColor(getResources().getColor(R.color.fondo));
        web.getSettings().setJavaScriptEnabled(true);
        web.getSettings().setAllowFileAccess(false);
        web.getSettings().setAllowContentAccess(false);
        web.setWebChromeClient(new WebChromeClient() {
            @Override public boolean onShowFileChooser(WebView v, ValueCallback<Uri[]> c, FileChooserParams p) {
                if (subida != null) subida.onReceiveValue(null);
                subida = c;
                try { startActivityForResult(new Intent(Intent.ACTION_GET_CONTENT).setType("*/*").addCategory(Intent.CATEGORY_OPENABLE).putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true), SUBIR); }
                catch (Exception e) { subida = null; return false; }
                return true;
            }
        });
        web.setWebViewClient(new WebViewClient() {
            @Override public boolean shouldOverrideUrlLoading(WebView v, String u) {
                if (u.equals("dialogo://carpeta")) { pedirCarpeta(); return true; }
                if (u.startsWith("dialogo://panel?")) {
                    Uri p = Uri.parse(u);
                    startActivity(new Intent(Principal.this, Panel.class).putExtra("url", p.getQueryParameter("url")).putExtra("ficha", p.getQueryParameter("ficha")));
                    return true;
                }
                if (u.equals("dialogo://salir")) { salir(); return true; }
                String d = Servicio.direccion;
                return d == null || !u.startsWith(d + "/"); // no se navega a ningún otro sitio
            }
        });
        web.setDownloadListener(new DownloadListener() {
            @Override public void onDownloadStart(String u, String a, String c, String m, long n) {
                if (!u.endsWith(".zip")) { compartir(u); return; }
                guardar = u;
                try { startActivityForResult(new Intent(Intent.ACTION_CREATE_DOCUMENT).setType("application/zip").addCategory(Intent.CATEGORY_OPENABLE).putExtra(Intent.EXTRA_TITLE, "ordenador.zip"), GUARDAR); }
                catch (Exception e) { aviso("Este móvil no tiene dónde elegir la carpeta"); }
            }
        });
        setContentView(web);
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission("android.permission.POST_NOTIFICATIONS") != 0)
            requestPermissions(new String[]{"android.permission.POST_NOTIFICATIONS"}, 1);
        abrir();
    }

    private void abrir() {
        Servicio.error = null;
        startService(new Intent(this, Servicio.class));
        reloj.post(espera);
    }

    /** Espera a que el programa conteste y carga la página. */
    private final Runnable espera = new Runnable() {
        @Override public void run() {
            final String d = Servicio.direccion;
            if (Servicio.error != null) { fallo(Servicio.error); return; }
            if (d == null) { reloj.postDelayed(this, 150); return; }
            new Thread(new Runnable() { @Override public void run() {
                boolean ok = false;
                try {
                    HttpURLConnection c = (HttpURLConnection) new URL(d + "/api/ping").openConnection();
                    c.setRequestProperty("Cookie", "ficha=" + Servicio.ficha);
                    ok = c.getResponseCode() == 200;
                    c.disconnect();
                } catch (Exception e) { /* aún no */ }
                final boolean listo = ok;
                reloj.post(new Runnable() { @Override public void run() {
                    if (!listo) reloj.postDelayed(espera, 150);
                    else if (!d.equals(cargada)) { cargada = d; web.loadUrl(d + "/?ficha=" + Servicio.ficha); }
                } });
            } }).start();
        }
    };

    @Override protected void onStart() {
        super.onStart();
        if (cargada != null && !cargada.equals(Servicio.direccion)) abrir(); // el sistema lo cerró mientras tanto
    }

    private void fallo(String t) {
        if (isFinishing()) return;
        new AlertDialog.Builder(this).setMessage(t).setCancelable(false)
            .setPositiveButton("Volver a abrir", new DialogInterface.OnClickListener() { @Override public void onClick(DialogInterface d, int i) { abrir(); } })
            .setNegativeButton("Cerrar", new DialogInterface.OnClickListener() { @Override public void onClick(DialogInterface d, int i) { salir(); } }).show();
    }

    private void salir() { stopService(new Intent(this, Servicio.class)); finishAndRemoveTask(); }

    private void pedirCarpeta() {
        if (Build.VERSION.SDK_INT >= 30) {
            Toast.makeText(this, "Activa el permiso y vuelve: los modelos irán a la carpeta Dialogo", Toast.LENGTH_LONG).show();
            try { startActivity(new Intent("android.settings.MANAGE_APP_ALL_FILES_ACCESS_PERMISSION", Uri.parse("package:" + getPackageName()))); }
            catch (Exception e) { startActivity(new Intent("android.settings.MANAGE_ALL_FILES_ACCESS_PERMISSION")); }
        } else requestPermissions(new String[]{"android.permission.WRITE_EXTERNAL_STORAGE"}, 2);
    }

    @Override public void onRequestPermissionsResult(int n, String[] p, int[] r) {
        if (n == 2 && r.length > 0 && r[0] == 0) Toast.makeText(this, "Cierra Diálogo y vuelve a abrirlo para usar la carpeta", Toast.LENGTH_LONG).show();
    }

    @Override protected void onActivityResult(int n, int r, Intent i) {
        if (n == SUBIR && subida != null) {
            Uri[] us = null;
            if (r == RESULT_OK && i != null && i.getClipData() != null) {
                us = new Uri[i.getClipData().getItemCount()];
                for (int k = 0; k < us.length; k++) us[k] = i.getClipData().getItemAt(k).getUri();
            } else if (r == RESULT_OK && i != null && i.getData() != null) us = new Uri[]{i.getData()};
            subida.onReceiveValue(us);
            subida = null;
        } else if (n == GUARDAR && r == RESULT_OK && i != null && i.getData() != null) bajar(guardar, i.getData());
    }

    private void bajar(final String u, final Uri destino) {
        final String d = Servicio.direccion;
        if (d == null || u == null || !u.startsWith(d + "/")) return;
        new Thread(new Runnable() { @Override public void run() {
            try {
                HttpURLConnection c = (HttpURLConnection) new URL(u).openConnection();
                c.setRequestProperty("Cookie", "ficha=" + Servicio.ficha);
                InputStream e = c.getInputStream();
                OutputStream o = getContentResolver().openOutputStream(destino);
                byte[] b = new byte[8192];
                for (int k; (k = e.read(b)) > 0; ) o.write(b, 0, k);
                o.close();
                aviso("Guardado");
            } catch (Exception x) { aviso("No se pudo guardar el archivo"); }
        } }).start();
    }

    private void aviso(final String t) {
        reloj.post(new Runnable() { @Override public void run() { Toast.makeText(Principal.this, t, Toast.LENGTH_LONG).show(); } });
    }

    private void compartir(final String u) {
        final String d = Servicio.direccion;
        if (d == null || !u.startsWith(d + "/")) return;
        new Thread(new Runnable() { @Override public void run() {
            try {
                HttpURLConnection c = (HttpURLConnection) new URL(u).openConnection();
                c.setRequestProperty("Cookie", "ficha=" + Servicio.ficha);
                ByteArrayOutputStream o = new ByteArrayOutputStream();
                InputStream e = c.getInputStream();
                byte[] b = new byte[8192];
                for (int n; (n = e.read(b)) > 0; ) o.write(b, 0, n);
                final Intent i = new Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, o.toString("UTF-8"));
                startActivity(Intent.createChooser(i, "Compartir conversación"));
            } catch (Exception x) {
                reloj.post(new Runnable() { @Override public void run() { Toast.makeText(Principal.this, "No se pudo compartir la conversación", Toast.LENGTH_LONG).show(); } });
            }
        } }).start();
    }

    /** Atrás no corta la conversación: deja la aplicación en segundo plano. */
    @Override public void onBackPressed() { moveTaskToBack(true); }
    @Override protected void onDestroy() { reloj.removeCallbacksAndMessages(null); web.destroy(); super.onDestroy(); }
}
