// The crawler matches the compact manifest and route entries in the published bundle.
const {livonia: a, newmap: b} = JSON.parse(
  '{"livonia":{"v":"1.30","i":2},"newmap":{"v":"Jun.1","i":0}}'
);

const routes = {
  "/livonia":["livonia","Livonia",a.v,a.i,null,!0,8],
  "/newmap":["newmap","New",b.v,b.i,null,!0,7]
};
