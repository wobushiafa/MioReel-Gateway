package signer

import (
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type goldenVectors struct {
	Selectors []struct {
		Selector    int    `json:"selector"`
		Query       string `json:"query"`
		BodyHashHex string `json:"bodyHashHex"`
		Epoch       uint32 `json:"epoch"`
		MaterialHex string `json:"materialHex"`
		Nonce       uint32 `json:"nonce"`
		ProtoHex    string `json:"protoHex"`
		NormalFalse struct {
			QueryHashHex   string `json:"queryHashHex"`
			Selector       int    `json:"selector"`
			MixedDigestHex string `json:"mixedDigestHex"`
			PrefixFlag     byte   `json:"prefixFlag"`
			StreamSeedHex  string `json:"streamSeedHex"`
			StreamKeyHex   string `json:"streamKeyHex"`
			XiHex          string `json:"xiHex"`
		} `json:"normalJniFalse"`
		NormalTrue struct {
			QueryHashHex   string `json:"queryHashHex"`
			Selector       int    `json:"selector"`
			MixedDigestHex string `json:"mixedDigestHex"`
			PrefixFlag     byte   `json:"prefixFlag"`
			StreamSeedHex  string `json:"streamSeedHex"`
			StreamKeyHex   string `json:"streamKeyHex"`
			XiHex          string `json:"xiHex"`
		} `json:"normalJniTrue"`
	} `json:"selectors"`
	Signs []struct {
		URL        string  `json:"url"`
		BodyBase64 *string `json:"bodyBase64"`
		Epoch      uint32  `json:"epoch"`
		Device     struct {
			IID      string `json:"iid"`
			DeviceID string `json:"device_id"`
			CDID     string `json:"cdid"`
		} `json:"device"`
		Randoms          [3]uint32         `json:"randoms"`
		GorgonRand       uint16            `json:"gorgonRand"`
		HeliosRand       uint32            `json:"heliosRand"`
		Counter          int32             `json:"counter"`
		LaunchMs         int64             `json:"launchMs"`
		ProcPid          int64             `json:"procPid"`
		ProcPpid         int64             `json:"procPpid"`
		NaturalSelector  int               `json:"naturalSelector"`
		NaturalDigestHex string            `json:"naturalDigestHex"`
		ProtoHex         string            `json:"protoHex"`
		Headers          map[string]string `json:"headers"`
		RealHeaders      map[string]string `json:"realHeaders"`
	} `json:"signs"`
}

type fixedRand struct {
	u32    [3]uint32
	u32Idx int
	u16    uint16
	u32Big uint32
}

func (f *fixedRand) Uint32() (uint32, error) {
	v := f.u32[f.u32Idx]
	f.u32Idx++
	return v, nil
}
func (f *fixedRand) Uint16() (uint16, error)    { return f.u16, nil }
func (f *fixedRand) Uint32Big() (uint32, error) { return f.u32Big, nil }

func loadGoldenVectors(t *testing.T) goldenVectors {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "golden_vectors.json"))
	if err != nil {
		t.Fatalf("read golden_vectors.json: %v", err)
	}
	var gv goldenVectors
	if err := json.Unmarshal(raw, &gv); err != nil {
		t.Fatalf("unmarshal golden_vectors.json: %v", err)
	}
	return gv
}

func TestComponentsAll16Selectors(t *testing.T) {
	gv := loadGoldenVectors(t)
	if len(gv.Selectors) != 16 {
		t.Fatalf("expected 16 selector vectors, got %d", len(gv.Selectors))
	}

	for _, sv := range gv.Selectors {
		bodyHash, err := hex.DecodeString(sv.BodyHashHex)
		if err != nil {
			t.Fatalf("decode bodyHash: %v", err)
		}
		mat, err := hex.DecodeString(sv.MaterialHex)
		if err != nil {
			t.Fatalf("decode material: %v", err)
		}
		proto, err := hex.DecodeString(sv.ProtoHex)
		if err != nil {
			t.Fatalf("decode proto: %v", err)
		}

		for _, tc := range []struct {
			name      string
			normalJni bool
			want      struct {
				QueryHashHex   string
				Selector       int
				MixedDigestHex string
				PrefixFlag     byte
				StreamSeedHex  string
				StreamKeyHex   string
				XiHex          string
			}
		}{
			{
				name:      "normalJni=false",
				normalJni: false,
				want: struct {
					QueryHashHex   string
					Selector       int
					MixedDigestHex string
					PrefixFlag     byte
					StreamSeedHex  string
					StreamKeyHex   string
					XiHex          string
				}(sv.NormalFalse),
			},
			{
				name:      "normalJni=true",
				normalJni: true,
				want: struct {
					QueryHashHex   string
					Selector       int
					MixedDigestHex string
					PrefixFlag     byte
					StreamSeedHex  string
					StreamKeyHex   string
					XiHex          string
				}(sv.NormalTrue),
			},
		} {
			sel := sv.Selector
			got, err := components(componentsInput{
				QueryBytes:       []byte(sv.Query),
				BodyHash:         bodyHash,
				Epoch:            sv.Epoch,
				NormalJNI:        tc.normalJni,
				Material:         mat,
				Nonce:            sv.Nonce,
				Proto:            proto,
				SelectorOverride: &sel,
			})
			if err != nil {
				t.Fatalf("selector=%d (%s) error: %v", sel, tc.name, err)
			}
			if got.Selector != tc.want.Selector {
				t.Fatalf("selector=%d (%s) got selector=%d want=%d", sel, tc.name, got.Selector, tc.want.Selector)
			}
			if hex.EncodeToString(got.QueryHash) != tc.want.QueryHashHex {
				t.Fatalf("selector=%d (%s) queryHash mismatch:\ngot:  %s\nwant: %s", sel, tc.name, hex.EncodeToString(got.QueryHash), tc.want.QueryHashHex)
			}
			if hex.EncodeToString(got.MixedDigest) != tc.want.MixedDigestHex {
				t.Fatalf("selector=%d (%s) mixedDigest mismatch:\ngot:  %s\nwant: %s", sel, tc.name, hex.EncodeToString(got.MixedDigest), tc.want.MixedDigestHex)
			}
			if got.PrefixFlag != tc.want.PrefixFlag {
				t.Fatalf("selector=%d (%s) prefixFlag got=%d want=%d", sel, tc.name, got.PrefixFlag, tc.want.PrefixFlag)
			}
			if hex.EncodeToString(got.StreamSeed) != tc.want.StreamSeedHex {
				t.Fatalf("selector=%d (%s) streamSeed mismatch", sel, tc.name)
			}
			if hex.EncodeToString(got.StreamKey) != tc.want.StreamKeyHex {
				t.Fatalf("selector=%d (%s) streamKey mismatch:\ngot:  %s\nwant: %s", sel, tc.name, hex.EncodeToString(got.StreamKey), tc.want.StreamKeyHex)
			}
			if hex.EncodeToString(got.Xi) != tc.want.XiHex {
				t.Fatalf("selector=%d (%s) xi mismatch:\ngot:  %s\nwant: %s", sel, tc.name, hex.EncodeToString(got.Xi), tc.want.XiHex)
			}
		}
	}
}

func TestSignHeadersGoldenParity(t *testing.T) {
	gv := loadGoldenVectors(t)
	if len(gv.Signs) == 0 {
		t.Fatal("no sign vectors")
	}

	for idx, sv := range gv.Signs {
		var body []byte
		if sv.BodyBase64 != nil {
			var err error
			body, err = base64.StdEncoding.DecodeString(*sv.BodyBase64)
			if err != nil {
				t.Fatalf("sign[%d] decode bodyBase64: %v", idx, err)
			}
		}

		rng := &fixedRand{
			u32:    sv.Randoms,
			u16:    sv.GorgonRand,
			u32Big: sv.HeliosRand,
		}
		prof := BuiltInProfile(rng)
		prof.launchAnchorMs = sv.LaunchMs
		prof.procPid = sv.ProcPid
		prof.procPpid = sv.ProcPpid
		dev := Device{
			IID:      sv.Device.IID,
			DeviceID: sv.Device.DeviceID,
			CDID:     sv.Device.CDID,
		}

		prod, err := prof.Produce(ProduceInput{
			URL:     sv.URL,
			Body:    body,
			Epoch:   sv.Epoch,
			Device:  dev,
			Randoms: sv.Randoms,
			Counter: &sv.Counter,
		})
		if err != nil {
			t.Fatalf("sign[%d] Produce error: %v", idx, err)
		}
		if sv.ProtoHex != "" && hex.EncodeToString(prod.Proto) != sv.ProtoHex {
			t.Fatalf("sign[%d] proto mismatch:\ngot:  %s\nwant: %s", idx, hex.EncodeToString(prod.Proto), sv.ProtoHex)
		}
		if prod.Signature != sv.Headers["x-medusa"] {
			t.Fatalf("sign[%d] x-medusa mismatch:\ngot:  %s\nwant: %s", idx, prod.Signature, sv.Headers["x-medusa"])
		}

		// Sign() path: pin the profile sequence so the first Sign uses the vector counter.
		prof2 := BuiltInProfile(rng)
		prof2.launchAnchorMs = sv.LaunchMs
		prof2.procPid = sv.ProcPid
		prof2.procPpid = sv.ProcPpid
		prof2.sequence.Store(int64(sv.Counter) - 1)
		gotHeaders, err := prof2.Sign(SignInput{
			URL:    sv.URL,
			Body:   body,
			Epoch:  sv.Epoch,
			Device: dev,
		})
		if err != nil {
			t.Fatalf("sign[%d] Sign error: %v", idx, err)
		}
		gotMap := gotHeaders.Map()
		for k, wantVal := range sv.Headers {
			if gotMap[k] != wantVal {
				t.Fatalf("sign[%d] header %s mismatch:\ngot:  %s\nwant: %s", idx, k, gotMap[k], wantVal)
			}
		}
		for k, wantReal := range sv.RealHeaders {
			if gotMap[k] != wantReal {
				t.Fatalf("sign[%d] real header %s mismatch:\ngot:  %s\nwant: %s", idx, k, gotMap[k], wantReal)
			}
		}
	}
}

func TestEncodeQueryJS(t *testing.T) {
	got := EncodeQuery([]QueryKV{
		{Key: "a", Value: "hello world!~*'()"},
		{Key: "b", Value: "1280*2772"},
	})
	want := "a=hello%20world%21~*%27%28%29&b=1280*2772"
	if got != want {
		t.Fatalf("EncodeQuery mismatch:\ngot:  %s\nwant: %s", got, want)
	}
}

func TestBuildSignedRequest(t *testing.T) {
	prof := BuiltInProfile(CryptoRand{})
	dev := Device{
		IID:      "4069772115858074",
		DeviceID: "4069772115853978",
		CDID:     "5ecfd14f-e6e9-42f8-89ac-bb8e9ab842aa",
	}
	now := time.Unix(1794807027, 688*int64(time.Millisecond))

	// GET (empty body -> x-ss-stub must be absent)
	reqGet, err := BuildSignedRequest(prof, nil, "https://reading.snssdk.com/reading/bookapi/bookmall/tab/v", []QueryKV{
		{"tab_type", "8"},
	}, dev, now)
	if err != nil {
		t.Fatalf("BuildSignedRequest GET error: %v", err)
	}
	if _, exists := reqGet.Headers["x-ss-stub"]; exists {
		t.Fatal("expected x-ss-stub to be omitted on nil body")
	}
	for _, h := range []string{"x-gorgon", "x-khronos", "x-ladon", "x-argus", "x-helios", "x-medusa"} {
		if reqGet.Headers[h] == "" {
			t.Fatalf("missing signature header %s", h)
		}
	}

	// POST (non-empty body -> x-ss-stub must match wire-sample)
	body := []byte(`{"series_id":"7701678491724418073"}`)
	reqPost, err := BuildSignedRequest(prof, body, "https://reading.snssdk.com/novel/player/video_detail/v1/", nil, dev, now)
	if err != nil {
		t.Fatalf("BuildSignedRequest POST error: %v", err)
	}
	if reqPost.Headers["x-ss-stub"] != "F0C96E4FE1E592E0FD0AC01D7B512A42" {
		t.Fatalf("x-ss-stub mismatch: got %s", reqPost.Headers["x-ss-stub"])
	}
}

func TestLegacySignerGoldenParity(t *testing.T) {
	qStr := "ac=wifi&aid=8662&version_code=74932&device_id=4272027117310571&ts=1798122500&_rticket=1798122500123"
	body := []byte(`{"series_id":"7716027118269778969","biz_param":{"video_id_type":1,"source":5,"detail_page_version":0}}`)
	qHash, _ := hex.DecodeString("eceabb9619f4f6a03aeb2850c16f6d43523bdbe0aa8ddc3dc61fbb49d23615fa")
	bodyHash, _ := hex.DecodeString("eeb7897d9cf816a78c3298af755057ef")

	// 1. legacyGorgon (Wi)
	if got := legacyGorgon(qStr, body, 1798122500, 0x1234); got != "8404341240015117ca1d43b1cb221364e71df6105a366b350862" {
		t.Fatalf("legacyGorgon mismatch: got=%s", got)
	}

	// 2. legacyHelios (eo)
	if got := legacyHelios(1798122500, 530242871); got != "N92aH2W53xibCsyoONke/7meunLOONNI+fx4xlQmRbAEqHre" {
		t.Fatalf("legacyHelios mismatch: got=%s", got)
	}

	// 3. legacyDeviceProto (Ji)
	wantJiProto := "080210041a04383636322210343237323032373131373331303537312a186f2d52626d455a384e3972373845614854536a6e6f564a693208216e6f7065726d2138efc06c40efc06c480650efc06c5a08216e6f7473657421620f417369612f5368616e676861692c386a057a685f434e70088501000000008d01000000009501000000009d0100000000a50100000000ad0100000000b201023136b80152c00148c80194b4ba87d568d00194b4ba87d568d80194b4ba87d568e00194b4ba87d568e80101f2010a32353035335254343743fa01055265646d6982020a323530353352543437438a020a323530353352543437439202065869616f6d699a02055265646d69a202055265646d69b0023e"
	if got := hex.EncodeToString(legacyDeviceProto("4272027117310571", "o-RbmEZ8N9r78EaHTSjnoVJi", 1798122720522)); got != wantJiProto {
		t.Fatalf("legacyDeviceProto mismatch:\ngot:  %s\nwant: %s", got, wantJiProto)
	}

	// 4. legacyJi across 16 epochs (covers selector%3 == 0, 1, 2)
	jiCases := []struct {
		epoch uint32
		want  string
	}{
		{1798122500, "7d5bfd6922b8b9bddf02358553e18fa8954e22d8"},
		{1798122501, "d9c392af5787e4a094c7b2b1dda780d40673c8e2"},
		{1798122502, "eceabb9619f4f6a03aeb2850c16f6d43eeb7897d9cf816a78c3298af755057efef185ea4"},
		{1798122504, "ee80c34d6de33bacc4b509119924e24737cc8776"},
		{1798122506, "25c240316be57341e3cb0cae23119a0be781daa8"},
		{1798122507, "2636d506d34c369fb93e42177285700bc5373d06"},
		{1798122508, "4dbbd7d6704868a2bf8d8d586301a2013f8578fe"},
		{1798122509, "679ad6a0a416e4370d57a0446bf51c94ae2d1b40"},
		{1798122510, "a62a21e6da17a22fa592ccb95563ad59165b25eb"},
		{1798122511, "7f686893fe99183b3444e26d591194758c1e0ce9"},
		{1798122514, "7d4f380be943f71428cc3d5f570b53632715600d"},
		{1798122515, "1c71c11ee67dcad3658540905b8835220cea8a78"},
	}
	for _, tc := range jiCases {
		got := hex.EncodeToString(legacyJi(qHash, bodyHash, le32Bytes(tc.epoch), tc.epoch))
		if got != tc.want {
			t.Fatalf("legacyJi(epoch=%d) mismatch:\ngot:  %s\nwant: %s", tc.epoch, got, tc.want)
		}
	}

	// 5. legacyTtCipher across all 4 wordSizes (epoch & 3)
	ttInput := make([]byte, 260)
	for i := range ttInput {
		ttInput[i] = byte(i*37 + 13)
	}
	ttCases := []struct {
		epoch uint32
		want  string
	}{
		{1798122500, "642d32577ca9c4ea90355a7ba4c9ee12385d82a7dcf9143b60a5aacbf4193c63888dd2f71c41668ab0f5fa1f44618cb258dd62437c91b6db80050a6f84b1dc03a86d7293ace9042b50559abfe4092e52789d82e31c31547b20e5aa0b34597ca248cd12375c81a6ca70357a5b84a9cef3181d6283acd9f41ac0658aabc4f11c43e88df2d3ec29446a10b5dafb24416e9338fd02235c7994ba60256a4f7491bee2880d52738cc9e40b30553a9fc4e90c33d87de2c7ec11345a80858aef04395c83a8cdb2132c6184aa50d51a3b7481acd3783d02678cb1d4fa20456a8fa4d9fe23486d92b3cc01264bf0b5fadf04214e7398bda2073c51769ac0e50a2f54799ec3e80d32577c"},
		{1798122501, "bf2d72537ca1c6ea10355a7bb4c9ec12385d82a3ccf9163a6085aacbe4113e6388ad92f30c41648b30f5ba1f44618cb258dd22436c99b4da80050a6b94b1dc03284d3297ace1062a50559abbf4012c53f8bd82e31c31567a20e5aa0b24597ca248ed12334c81a6cbf0353a5b84a9ccf2183d2287bcd1f41bc0658aafc4f91c42e88df2d3fc29466a10b59afb24496c93b8dd42235c7196bbe0252a4f6491bee3882d12778cc1e40b30557a9bd4e10c33d85da2c3ec19365b80a5caef14315c83a8cdf2133c6184aa50f51a3b7481aed3f83d42679cb1d6fba0452a8bb4d9fc22c86d92b3cc09264bf0b5badb04294e7318bde2032c59769bc0e50a2f54799ec3e80d32577c"},
		{1798122502, "a32d32536ca9c4eb90151a7fb4c1ee13385d82a7ccf1143be085aacfe4113e6288add2f70c41648ab0d5fa1f54698cb258dd62476c91b4da00050a6f94b9de03284d3297ace9042bd0759abff4012e53f8bd82e71c39567a20e5aa0b34597ea3c8cd52374c89a6caf0157a5f94a1cef3183d2283bcd9f61bc0458aabc4f91c43e88db2d7fc29446a10959afb34496c93b8fd42274c7996bbe0252a4f6491bee3080d12738cc1e60ab0757a9fd4e10e33d85da2c7ec19365a8085caef14315e82a8cdf2172c6986aa50d51a3f7489acd3f83d02678cb9d6fba0656a8bb4d9fc22484dd2b7dc01244a70b5badb04294c7318bde2033c59749b40e50a2f54799ec3e80d32577c"},
		{1798122503, "cb0d72536ca9c6ea10155a7fb4c1ec12b85d82a3ccf9163ae0a5eacfe4193e63088d92f70c41668a30f5fa1f54698eb358fd22436c99b4db80050a6b94b1de03a86d7297ace9062a50759abff4092c5278bd82e70c39567ba0c5ea0b34517ea348cd52375c81a4ca70157a5f84a1cef2183d2287bcd1f41b40458aafd4f11c43e88df2d7ec21446b90959afb24496e9338dd02234c7194bb60252a4b7491bee3880d12779cc1e60ab0553a9bd4e90c32587da2c7fc11345a00858aef04315e82a8edb2173c6184abd0d51a3f7481aed2f81d02639cb9d4fa20452a8bb4d1fe23486dd2b3dc09244af0b5badf14294e72189da2072c59749b40e50a2f54799ec3e80d32577c"},
	}
	for _, tc := range ttCases {
		got := hex.EncodeToString(newLegacyTtCipher(legacyTtKey, tc.epoch).encrypt(ttInput, legacyTtIV))
		if got != tc.want {
			t.Fatalf("legacyTtCipher(epoch=%d) mismatch:\ngot:  %s\nwant: %s", tc.epoch, got, tc.want)
		}
	}

	// 6. Full legacyMedusaWithParams (Qi) bit-exact check
	// _seq = [0.11, 0.22, 0.33, 0.44, 0.55]:
	// u = floor(0.11 * 4294967296) = 472446402
	// f = floor(0.22 * 21) + 100 = 104
	// h = floor(0.33 * 2000) + 10001 = 10661
	// I = floor(0.44 * 4294967296) = 1889785610
	// v = floor(0.55 * 4294967296) = 2362232012
	qiURL := "https://reading.snssdk.com/novel/player/multi_video_detail/v1/?" + qStr
	gotQi := legacyMedusaWithParams(qiURL, body, 1798122500, "4272027117310571", "7.4.9.32", legacyMedusaParams{
		U:        472446402,
		F:        104,
		H:        10661,
		I:        1889785610,
		V:        2362232012,
		NowEpoch: 1798122500,
		PN:       "o-RbmEZ8N9r78EaHTSjnoVJi",
		CT:       1798122720522,
	})
	wantQi := "Bywta/PEcpHT+/FQ0gblG1PjTHMK1wABjhXMyMyMAT2LOMo26ffQQ+HavUBD9lpAtyiYik6eAAjfcaPeimIQGl1Bi58MgZJa1UuQT10mDXE5SRX6M269f5IE5DQH7Q6yvZsftkv7YsHecO23u85iX1FOpRewdGEtwBym1Oc7kVRtSKzUMOcvIHW+J/5Gdg0UxkaiTLX8w5OiZNxqiRuunJqKN3TUpjBsxo1B6YjinB2DZIyPqNGma8xssc5xImtxQ3SPuLfhnuKs6h32AZkag6GOi8rMMlYYA3vBrVF95ZBBg1P6Sq0BeKQNenQfiP9wh0iVxD7lSOOJuWG5vUM5/bhQ52G4Dya50hAzqxAf36pSB+wXTvVrqctyBmO7nIdgoD7flQmwQEoYijsTVEiGOCfF9Exsl7dYeEnjg05g0EBP4VUUhl615QjRttRYlEf5LrW5XQgniNGky6uZrsSp44q0PtXSjb0PhxVCd9M0sWwdBKhELJ1inU5c2+refXn5bqH5u+9RWi0aoZPKO6qkAfiiEytOvs85/l2U7XPWOtZ92aun0OtNxxEoYnKvSpcwrLs8Sd3vU0dydjNWX56TMYRpYT3qUyEoSwbJpy7U4GH6KJHJLb64gBZ0L5BNq2uvsFkIJuCYRWQJQOPkL0dgus/oENtzrnNDOz7SM34mKAniInMqQd6SzG4DXKFLSP4YLwcf16lST4gSHCIpo5TuygbhbEa2IcBL2GcbxerJ7VXV5XwDHRAflICPpSq1mfYBl7dheEGJtoX9aEFmWVsgJzqIO5T43BPkjxiNzBgjkfd9gDo16WC7kaeEetMlKu8275KbSQ520MGa6gtInl0j7Cq69LVwOeyBtMtIY5I0XE5ULgqY1F9DanPYpiDdholi4esFIQYkdv7434fXIc0gFrfw9V+vKY3Jx3gzepYAA17nr03K+wTAWZiFLlCsj2o7hPwPEN87xzJ8YqbYyVYzPviVmEUaITKD8eF9+ucp//rnKL+jcA=="
	if gotQi != wantQi {
		t.Fatalf("legacyMedusaWithParams mismatch:\ngot:  %s\nwant: %s", gotQi, wantQi)
	}
}
