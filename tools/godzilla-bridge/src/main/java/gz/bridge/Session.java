package gz.bridge;

import core.imp.Cryption;
import core.imp.Payload;
import core.shell.ShellEntity;
import java.util.concurrent.locks.ReentrantLock;

/**
 * 单个哥斯拉会话。同一会话内的所有目标操作通过 lock 串行化，
 * 避免 Cipher/HttpResponse/缓存等非线程安全状态互相污染。
 */
public final class Session {
    public static final long IDLE_TIMEOUT_MS = 30L * 60L * 1000L;

    public static final class WorkerShell extends ShellEntity {
        private String c2ProfileYaml;

        public void setC2ProfileYaml(String yaml) {
            this.c2ProfileYaml = yaml;
        }

        @Override
        public String getC2Profile() {
            if (c2ProfileYaml != null) return c2ProfileYaml;
            return super.getC2Profile();
        }
    }

    public final String id;
    public final String payloadName;
    public final String cryptionName;
    public final ReentrantLock lock = new ReentrantLock();
    public final WorkerShell shell;
    public final Cryption cryption;
    public final Payload payload;

    private volatile long lastActive;

    public Session(String id, String payloadName, String cryptionName,
                   WorkerShell shell, Cryption cryption, Payload payload) {
        this.id = id;
        this.payloadName = payloadName;
        this.cryptionName = cryptionName;
        this.shell = shell;
        this.cryption = cryption;
        this.payload = payload;
        this.lastActive = System.currentTimeMillis();
    }

    public void touch() {
        lastActive = System.currentTimeMillis();
    }

    public boolean expired() {
        return System.currentTimeMillis() - lastActive > IDLE_TIMEOUT_MS;
    }

    public void close() {
        try {
            payload.close();
        } catch (Throwable ignored) {
            // 目标不可达时仍允许关闭会话。
        }
    }
}
