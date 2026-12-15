package main

// Compilaciones oficiales de llama.cpp, fijadas a una versión y con su suma SHA-256 publicada.
// Para actualizar: cambiar la versión y regenerar la tabla con los datos de la página de la versión.

const versionMotor = "b13344"
const urlMotor = "https://github.com/ggml-org/llama.cpp/releases/download/" + versionMotor + "/"

type Paquete struct {
	SHA256 string
	MB     int
}

var paquetes = map[string]Paquete{
	"cudart-llama-b13344-bin-ubuntu-cuda-12.8-x64.tar.gz":   {"751e340611cba0a2eb69342760c2d638834a48f5c9059fc5ea76cb30c6719232", 567},
	"cudart-llama-b13344-bin-ubuntu-cuda-13.5-arm64.tar.gz": {"913bb72153ddc0695a7e4af98dc96f505169efee558f433e78e0cedf198b29f8", 534},
	"cudart-llama-b13344-bin-ubuntu-cuda-13.5-x64.tar.gz":   {"d311c1f0657501e3d6dec88f2a12609ad3d5a4713283edb45fbfd18996c536cc", 424},
	"cudart-llama-bin-win-cuda-12.4-x64.zip":                {"8c79a9b226de4b3cacfd1f83d24f962d0773be79f1e7b75c6af4ded7e32ae1d6", 373},
	"cudart-llama-bin-win-cuda-13.5-arm64.zip":              {"f89e7b2457f627d052dd99f42205ddfd01964454809754cdc649cffc74320dca", 266},
	"cudart-llama-bin-win-cuda-13.5-x64.zip":                {"c2bf4cc202bfbaaa7a0b75f5082457c3811326947bb216059b72839d844e9cba", 407},
	"llama-b13344-bin-linux-arm64-snapdragon.tar.gz":        {"3fcd879ccd32b20b5021094ad63a4ec4775466c17ec77bb56cc1f42bde9f7f10", 28},
	"llama-b13344-bin-ubuntu-arm64.tar.gz":                  {"af716e936aa549793ec51d8c3eb5166e39ec151cac7a53dd3afd53990f891a93", 19},
	"llama-b13344-bin-ubuntu-cuda-12.8-x64.tar.gz":          {"fe15a1a573708564f7300df713183e0a888fda280630491ef8f012d746b07e13", 231},
	"llama-b13344-bin-ubuntu-cuda-13.5-arm64.tar.gz":        {"ee3c9d4c11ea5f2c0bf49f34a903660379da4074f80709d1950aeb1ade9f52e0", 212},
	"llama-b13344-bin-ubuntu-cuda-13.5-x64.tar.gz":          {"108342bf4948a9b74d5075b6c1457355409963ccf310d63e07fc5499d4dd3a59", 216},
	"llama-b13344-bin-ubuntu-openvino-2026.5.1-x64.tar.gz":  {"fbc240497d2af5b4cd9693bb86616dde13409477f0e4b91b927a29e3e65bc8f6", 120},
	"llama-b13344-bin-ubuntu-rocm-10.0-x64.tar.gz":          {"2e9a8c8084d120a7b97469e5f017634ece082f470a1ce3b58e640e840ce77ec4", 426},
	"llama-b13344-bin-ubuntu-sycl-fp16-x64.tar.gz":          {"4a40815cc2f9c18b7dcd845927d3e40a38fe04c4782d368bf5af1abeb53f115d", 72},
	"llama-b13344-bin-ubuntu-vulkan-arm64.tar.gz":           {"9fec674aec0e19265e688c2e3851d4083ec33dafd81e6c2212e560f51ebd858d", 23},
	"llama-b13344-bin-ubuntu-vulkan-x64.tar.gz":             {"779da3c15090c78b81b2c52c5ed1e53e9d67d23f5c3470be6005062f15f9c54d", 28},
	"llama-b13344-bin-ubuntu-x64.tar.gz":                    {"aff9300f46ed176005eec173adf59d340ee6465031a9e31afe20f6170e1ad247", 23},
	"llama-b13344-bin-win-cpu-arm64.zip":                    {"5ca8f5250127eeb3b66c1747b12a3b2ed65a0e9881c0353009742398d6283a25", 15},
	"llama-b13344-bin-win-cpu-x64.zip":                      {"bbb7c26ad45825c2d794d6689f87d7553c979bf5b7cbebf0f58ef556e258d12e", 26},
	"llama-b13344-bin-win-cuda-12.4-x64.zip":                {"498fe253681ef257755a6ea51ab310bdc0f9e938cd1bade20031f42533d2d43d", 370},
	"llama-b13344-bin-win-cuda-13.5-arm64.zip":              {"f97e75f30f21fb1ced933eaf8880c6366340106a699c158a23e97ff292e9201c", 206},
	"llama-b13344-bin-win-cuda-13.5-x64.zip":                {"8759477776b99f7da2502d624cedea9d364c5c925f1fb02aa3ab1337b91f081d", 218},
	"llama-b13344-bin-win-opencl-adreno-arm64.zip":          {"8ff8c67fe2a99b9e0d0b2234c196b44f0e42cf57045a6daa1f043e5871af7016", 16},
	"llama-b13344-bin-win-openvino-2026.5.1-x64.zip":        {"d8f268eb680b0a721c96f497d0e0d69fe414143d2767f7dbe89434335104e797", 105},
	"llama-b13344-bin-win-rocm-10.0-x64.zip":                {"2fad839670348edf3688a1505c49d0f33b17beec05261ba80ef2925256b96272", 424},
	"llama-b13344-bin-win-sycl-x64.zip":                     {"01d526ae1289bfd96c7046cd2a785d8561de745b71d0d05c97e41508f16c58e2", 170},
	"llama-b13344-bin-win-vulkan-arm64.zip":                 {"f0333177008e6dfb319274f25280edc2622816fb0ee9cc7d8a3c8b5cd54e324e", 18},
	"llama-b13344-bin-win-vulkan-x64.zip":                   {"25b9d2e97491b646e4f5b2f7359875200c7ac8e61c24f1eca0e20fb46dfe205d", 29},
}
