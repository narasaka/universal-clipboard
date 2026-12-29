package dev.uclip;

import android.content.ClipData;
import android.content.ClipDescription;
import android.content.IOnPrimaryClipChangedListener;
import android.os.IBinder;
import android.os.PersistableBundle;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.io.PrintStream;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.util.Base64;

/**
 * Runs on the phone as the adb shell user via app_process and bridges the
 * Android primary clip over stdin and stdout, one line per message:
 *
 *   phone -> computer   "READY", "CLIP <base64 utf-8>", "PONG", "AWAKE", "ASLEEP", "ERR <reason>"
 *   computer -> phone   "SET <base64 utf-8>", "RESEND <age millis> <base64 utf-8>", "PING"
 *
 * Android may display a clipboard access notice for the shell user.
 */
public final class Server {
    private static final String PACKAGE = "com.android.shell";
    private static final long SCREEN_POLL_MILLIS = 5000;
    private static final Base64.Encoder ENC = Base64.getEncoder();
    private static final Base64.Decoder DEC = Base64.getDecoder();

    private final Object clipboard;
    private final Method getClip;
    private final Method setClip;
    private final Method addListener;
    private final PrintStream out;
    private final int limit;
    // Text this side last saw or wrote, so our own writes are not echoed back.
    private String last;

    private Server(PrintStream out, int limit) throws Exception {
        this.out = out;
        this.limit = limit;
        Class<?> sm = Class.forName("android.os.ServiceManager");
        IBinder binder = (IBinder) sm.getMethod("getService", String.class).invoke(null, "clipboard");
        if (binder == null) {
            throw new IllegalStateException("clipboard service unavailable");
        }
        Class<?> stub = Class.forName("android.content.IClipboard$Stub");
        clipboard = stub.getMethod("asInterface", IBinder.class).invoke(null, binder);
        Class<?> iface = Class.forName("android.content.IClipboard");
        getClip = find(iface, "getPrimaryClip");
        setClip = find(iface, "setPrimaryClip");
        addListener = find(iface, "addPrimaryClipChangedListener");
    }

    // IClipboard signatures gain an attribution tag (API 31) and a device id
    // (API 34). Pick the longest overload and fill arguments by type.
    private static Method find(Class<?> iface, String name) throws NoSuchMethodException {
        Method best = null;
        for (Method m : iface.getMethods()) {
            if (m.getName().equals(name) && (best == null || m.getParameterCount() > best.getParameterCount())) {
                best = m;
            }
        }
        if (best == null) {
            throw new NoSuchMethodException(name);
        }
        return best;
    }

    private Object call(Method m, Object first) throws Exception {
        Class<?>[] types = m.getParameterTypes();
        Object[] args = new Object[types.length];
        boolean sawPackage = false;
        for (int i = 0; i < types.length; i++) {
            Class<?> t = types[i];
            if (t == String.class) {
                // The first string is the calling package; any later one is the attribution tag.
                args[i] = sawPackage ? null : PACKAGE;
                sawPackage = true;
            } else if (t == int.class) {
                args[i] = 0; // user 0, then Context.DEVICE_ID_DEFAULT
            } else if (t == boolean.class) {
                args[i] = false;
            } else {
                args[i] = first;
            }
        }
        return m.invoke(clipboard, args);
    }

    private String read() throws Exception {
        ClipData clip = (ClipData) call(getClip, null);
        if (clip == null || clip.getItemCount() == 0) {
            return null;
        }
        PersistableBundle extras = clip.getDescription().getExtras();
        if (extras != null && extras.getBoolean(ClipDescription.EXTRA_IS_SENSITIVE, false)) {
            return null;
        }
        CharSequence text = clip.getItemAt(0).getText();
        return text == null ? null : text.toString();
    }

    private synchronized void onChanged() {
        try {
            String text = read();
            if (text == null || text.isEmpty()) {
                last = null;
                return;
            }
            if (text.equals(last)) {
                return;
            }
            last = text;
            byte[] data = text.getBytes(StandardCharsets.UTF_8);
            if (data.length <= limit) {
                send("CLIP " + ENC.encodeToString(data));
            }
        } catch (Exception e) {
            send("ERR read " + e.getClass().getSimpleName());
        }
    }

    private synchronized void write(String text) throws Exception {
        call(setClip, ClipData.newPlainText("UClip", text));
        last = text;
    }

    private synchronized void resend(long ageMillis, String text) throws Exception {
        ClipData clip = (ClipData) call(getClip, null);
        long copiedAt = clip == null ? 0 : clip.getDescription().getTimestamp();
        if (copiedAt > System.currentTimeMillis() - ageMillis) {
            last = null;
            onChanged();
            return;
        }
        write(text);
    }

    private synchronized void send(String line) {
        out.println(line);
        out.flush();
    }

    private void reportScreenChanges() {
        try {
            Class<?> sm = Class.forName("android.os.ServiceManager");
            IBinder binder = (IBinder) sm.getMethod("getService", String.class).invoke(null, "power");
            Object power = Class.forName("android.os.IPowerManager$Stub")
                    .getMethod("asInterface", IBinder.class).invoke(null, binder);
            Method isInteractive = Class.forName("android.os.IPowerManager").getMethod("isInteractive");
            boolean reportedAwake = true;
            while (true) {
                boolean awake = (Boolean) isInteractive.invoke(power);
                if (awake != reportedAwake) {
                    send(awake ? "AWAKE" : "ASLEEP");
                    reportedAwake = awake;
                }
                Thread.sleep(SCREEN_POLL_MILLIS);
            }
        } catch (Exception e) {
            send("AWAKE");
        }
    }

    private void run() throws Exception {
        // Leave whatever is already copied alone; only report new copies.
        synchronized (this) {
            last = read();
        }
        IOnPrimaryClipChangedListener listener = new IOnPrimaryClipChangedListener.Stub() {
            @Override
            public void dispatchPrimaryClipChanged() {
                onChanged();
            }
        };
        // A callback on a Binder thread must never precede READY.
        synchronized (this) {
            call(addListener, listener);
            send("READY");
        }
        Thread screen = new Thread(this::reportScreenChanges, "uclip-screen");
        screen.setDaemon(true);
        screen.start();

        BufferedReader in = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8));
        String line;
        while ((line = in.readLine()) != null) {
            if (line.startsWith("SET ")) {
                try {
                    write(new String(DEC.decode(line.substring(4).trim()), StandardCharsets.UTF_8));
                } catch (Exception e) {
                    // Binder can reject a single large transaction. Keep listening.
                    send("ERR write " + e.getClass().getSimpleName());
                }
            } else if (line.startsWith("RESEND ")) {
                try {
                    String[] parts = line.split(" ", 3);
                    resend(Long.parseLong(parts[1]), new String(DEC.decode(parts[2].trim()), StandardCharsets.UTF_8));
                } catch (Exception e) {
                    send("ERR write " + e.getClass().getSimpleName());
                }
            } else if (line.equals("PING")) {
                send("PONG");
            }
        }
        // The computer closed the connection.
        System.exit(0);
    }

    public static void main(String[] args) {
        // app_process prints framework noise to stdout on some devices; keep
        // the protocol on a private copy and send stray output to stderr.
        PrintStream out = new PrintStream(new java.io.FileOutputStream(java.io.FileDescriptor.out), true);
        System.setOut(System.err);
        int limit = 5 << 20;
        if (args.length > 0) {
            limit = Integer.parseInt(args[0]);
        }
        try {
            new Server(out, limit).run();
        } catch (Throwable t) {
            Throwable cause = t;
            while (cause.getCause() != null) {
                cause = cause.getCause();
            }
            out.println("ERR " + cause.getClass().getSimpleName());
            out.flush();
            System.exit(1);
        }
    }
}
