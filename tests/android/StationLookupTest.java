package org.chelaileopen.app.core;

public final class StationLookupTest {
    private static Models.NearStation station(String id, String physicalId) {
        Models.NearStation station = new Models.NearStation();
        station.sn = "同名公交站";
        station.sId = id;
        station.physicalStId = physicalId;
        return station;
    }

    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        Models.NearStations result = new Models.NearStations();
        check(result.findByStationId("target") == null, "空结果不能打开站点");
        result.stations.add(station("other", "nearby-platform"));
        result.stations.add(station("target", ""));
        check(result.findByStationId("target") == null, "缺少物理站台 ID 时不能退到同名站");
        Models.NearStation matched = station("target", "target-platform");
        result.stations.add(matched);
        check(result.findByStationId("target") == matched, "跳过无物理 ID 的项，取确切命中");
        check(result.findByStationId("unknown") == null, "无精确匹配时不要猜测");
        result.stations.add(station("", "missing-sid-platform"));
        check(result.findByStationId("") == null, "空 ID 不是有效匹配");
        check(result.findByStationId(null) == null, "兼容缺失的搜索 ID");
        System.out.println("StationLookupTest OK");
    }
}
