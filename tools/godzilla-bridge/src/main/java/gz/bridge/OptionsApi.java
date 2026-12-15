package gz.bridge;

import core.ApplicationContext;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/** 能力清单：全部来自哥斯拉运行时注解与注册表，前端不维护第二份矩阵。 */
public final class OptionsApi {
    public static final String DEFAULT_C2_PROFILE = "ARTEX_DEFAULT";

    private OptionsApi() {}

    public static Map<String, Object> options() {
        RuntimeAdapter.init();
        Map<String, Object> result = new LinkedHashMap<String, Object>();
        result.put("version", ApplicationContext.VERSION);

        String[] payloads = ApplicationContext.getAllPayload();
        List<Object> payloadList = new ArrayList<Object>();
        payloadList.addAll(Arrays.asList(payloads));
        result.put("payloads", payloadList);

        Map<String, Object> matrix = new LinkedHashMap<String, Object>();
        Map<String, Object> c2Matrix = new LinkedHashMap<String, Object>();
        for (String payload : payloads) {
            String[] cryptions = ApplicationContext.getAllCryption(payload);
            List<Object> list = new ArrayList<Object>();
            list.addAll(Arrays.asList(cryptions));
            matrix.put(payload, list);

            List<Object> profiles = new ArrayList<Object>();
            profiles.add(DEFAULT_C2_PROFILE);
            String[] builtin = ApplicationContext.listC2Profile(payload);
            if (builtin != null) profiles.addAll(Arrays.asList(builtin));
            c2Matrix.put(payload, profiles);
        }
        result.put("cryptions", matrix);
        result.put("matrix", matrix);
        result.put("c2Profiles", c2Matrix);

        List<Object> plugins = new ArrayList<Object>();
        plugins.addAll(RuntimeAdapter.pluginMetadata());
        result.put("plugins", plugins);
        result.put("pluginsEnabled", Boolean.parseBoolean(System.getenv("GZ_ENABLE_PLUGINS")));
        return result;
    }

    public static boolean isValidCombo(String payload, String cryption) {
        RuntimeAdapter.init();
        for (String name : ApplicationContext.getAllCryption(payload)) {
            if (name.equals(cryption)) return true;
        }
        return false;
    }

    public static boolean isC2(String payload, String cryption) {
        RuntimeAdapter.init();
        try {
            Object instance = ApplicationContext.getCryption(payload, cryption);
            return instance instanceof core.c2profile.cryption.C2Channel;
        } catch (Throwable e) {
            return cryption != null && cryption.endsWith("_C2");
        }
    }

    public static String[] c2Profiles(String payload) {
        RuntimeAdapter.init();
        List<String> result = new ArrayList<String>();
        result.add(DEFAULT_C2_PROFILE);
        String[] builtin = ApplicationContext.listC2Profile(payload);
        if (builtin != null) result.addAll(Arrays.asList(builtin));
        return result.toArray(new String[0]);
    }
}
