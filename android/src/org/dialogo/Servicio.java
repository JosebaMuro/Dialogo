package org.dialogo;

import android.app.Notification;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.os.Build;
import android.os.Environment;
import android.os.IBinder;
import android.os.PowerManager;
import java.io.BufferedReader;
import java.io.File;
import java.io.InputStreamReader;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.util.Map;
import java.util.UUID;

/** Mantiene en marcha el programa de Diálogo, el mismo que en Windows y Linux, aunque la pantalla esté en otra aplicación. */
public class Servicio extends Service {
    static volatile String direccion;   // http://127.0.0.1:puerto
    static volatile String ficha;       // sin ella el servidor no contesta a otras aplicaciones
    static volatile String error;
    private Process proceso;
    private PowerManager.WakeLock despierto;

    @Override public IBinder onBind(Intent i) { return null; }

    @Override public int onStartCommand(Intent i, int f, int id) {
        startForeground(1, aviso());
        if (proceso == null) arrancar();
        return START_NOT_STICKY;
    }

    private Notification aviso() {
        Notification.Builder b = new Notification.Builder(this);
        NotificationManager nm = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        try { // los canales llegaron después de la versión de Android con la que se compila
            Class<?> c = Class.forName("android.app.NotificationChannel");
            Object canal = c.getConstructor(String.class, CharSequence.class, int.class).newInstance("dialogo", "Diálogo en marcha", 2);
            NotificationManager.class.getMethod("createNotificationChannel", c).invoke(nm, canal);
            Notification.Builder.class.getMethod("setChannelId", String.class).invoke(b, "dialogo");
        } catch (Exception e) { /* sin canal, Android usa el aviso básico */ }
        PendingIntent abrir = PendingIntent.getActivity(this, 0, new Intent(this, Principal.class), PendingIntent.FLAG_IMMUTABLE);
        return b.setSmallIcon(R.drawable.aviso).setContentTitle("Diálogo está abierto").setContentText("Toca para volver a la conversación")
                .setContentIntent(abrir).setOngoing(true).build();
    }

    private void arrancar() {
        error = null;
        try {
            ServerSocket s = new ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"));
            int puerto = s.getLocalPort();
            s.close();
            String libs = getApplicationInfo().nativeLibraryDir;
            ProcessBuilder pb = new ProcessBuilder(libs + "/libdialogo.so").redirectErrorStream(true).directory(getFilesDir());
            Map<String, String> e = pb.environment();
            String f = UUID.randomUUID().toString();
            e.put("DIALOGO_DATOS", new File(getFilesDir(), "datos").getPath());
            e.put("DIALOGO_PUERTO", String.valueOf(puerto));
            e.put("DIALOGO_FICHA", f);
            e.put("DIALOGO_LIBS", libs);
            e.put("DIALOGO_APK", getPackageCodePath());
            e.put("DIALOGO_MODELOS", new File(Environment.getExternalStorageDirectory(), "Dialogo/modelos").getPath());
            e.put("DIALOGO_SOC", chip());
            e.put("DIALOGO_DNS", dns());
            e.put("TMPDIR", getCacheDir().getPath());
            e.put("HOME", getFilesDir().getPath());
            final Process p = pb.start();
            proceso = p;
            ficha = f;
            direccion = "http://127.0.0.1:" + puerto;
            PowerManager pm = (PowerManager) getSystemService(POWER_SERVICE);
            despierto = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "dialogo:conversacion");
            despierto.setReferenceCounted(false);
            new Thread(new Runnable() { @Override public void run() { seguir(p); } }).start();
        } catch (Exception x) {
            error = "Diálogo no ha podido arrancar: " + x.getMessage();
            stopSelf();
        }
    }

    /** Lee lo que escribe el programa. @activo y @reposo dicen cuándo no hay que dejar dormir al móvil. */
    private void seguir(Process p) {
        String ultima = "";
        try {
            BufferedReader r = new BufferedReader(new InputStreamReader(p.getInputStream(), "UTF-8"));
            for (String l; (l = r.readLine()) != null; ) {
                if (l.equals("@activo")) despierto.acquire();
                else if (l.equals("@reposo")) { if (despierto.isHeld()) despierto.release(); }
                else { ultima = l; android.util.Log.i("Dialogo", l); }
            }
        } catch (Exception x) { /* se cerró */ }
        if (despierto.isHeld()) despierto.release();
        if (proceso == p) { error = "Diálogo se ha cerrado. " + ultima; direccion = null; stopSelf(); }
    }

    @Override public void onDestroy() {
        Process p = proceso;
        proceso = null;
        direccion = null;
        if (p != null) {
            try { p.getOutputStream().close(); } catch (Exception e) { p.destroy(); } // al cerrarle la entrada, se despide y para el motor
        }
        super.onDestroy();
    }

    private static String chip() {
        String s = "";
        try { // desde Android 12
            s = Build.class.getField("SOC_MANUFACTURER").get(null) + " " + Build.class.getField("SOC_MODEL").get(null);
        } catch (Exception e) { /* anterior */ }
        return (s + " " + Build.HARDWARE).trim();
    }

    private String dns() {
        StringBuilder b = new StringBuilder();
        try {
            ConnectivityManager c = (ConnectivityManager) getSystemService(Context.CONNECTIVITY_SERVICE);
            LinkProperties l = c.getLinkProperties(c.getActiveNetwork());
            for (InetAddress a : l.getDnsServers()) b.append(a.getHostAddress()).append(',');
        } catch (Exception e) { /* sin red ahora mismo */ }
        return b + "1.1.1.1,8.8.8.8"; // por si se cambia de red con la aplicación abierta
    }
}
