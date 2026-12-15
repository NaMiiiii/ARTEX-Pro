package jmg.bridge;

/**
 * worker 统一错误结构。错误码为稳定字符串，供 Go 层映射 HTTP 状态；
 * message 为面向操作者的中文提示，禁止包含堆栈、路径或凭据原文。
 */
public class WorkerError extends Exception {
    private final String code;

    public WorkerError(String code, String message) {
        super(message);
        this.code = code;
    }

    public String getCode() {
        return code;
    }
}
