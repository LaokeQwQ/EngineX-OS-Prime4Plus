// #583, native ARMv7, with the official 5.4.0 Engine as the anchor fixture: in the 4-deck layout a player makes PlayerJogColorA and B, the two values an
// X1800 / X1850 waits for, and they lead to the colours of the two decks it has. And what such a mixer asks of Deck1 and Deck2 is told of these two decks,
// under the name it asked for; the BeatInfo stream tells it of the same two. All three stubs run here as Engine enters them; the real thing with a mixer:
// tools/az01-packer/connect-mixer-sandbox.py --mixer real.
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>

static struct { void **link; void *map; char name[64], colour[64]; } seen[2];
static unsigned made, led;
static int link_object[2];
static void fake_make(void **link, void *map, const struct engine_string *path) {
    assert(made < 2 && path->size == strlen(path->text));
    seen[made].link = link, seen[made].map = map;
    snprintf(seen[made].name, sizeof seen[made].name, "%s", path->text);
    *link = &link_object[made++];
}
static void fake_lead(void *link, const struct engine_string *path) {
    assert(led < 2 && link == &link_object[led] && path->size == strlen(path->text));
    snprintf(seen[led++].colour, sizeof seen[0].colour, "%s", path->text);
}

// Enters the site as the constructor does (r5 the object, fp its frame, r3 = isPlayer = 0) and comes back from the instruction behind it.
__attribute__((naked, noinline, target("arm"))) static void enter(void *site, void *object, void *frame, uint32_t *out) {
    __asm__("push {r3, r4-r11, lr}\n mov r5, r1\n mov r11, r2\n mov r4, #44\n mov r6, #66\n mov r7, #77\n mov r8, #88\n mov r9, #99\n mov r10, #110\n mov r3, #0\n bx r0\n"
            ".global layer_colours_back\n layer_colours_back:\n ldr r0, [sp]\n stm r0, {r2-r11}\n pop {r3, r4-r11, pc}\n");
}
extern char layer_colours_back[];

// The second place, a question of another unit: a link object has its own path at +0x30, property_get finds it by the name it was made with.
static struct value_link { char key[96]; uint32_t head[12]; struct engine_string says; char leads[96]; } value_links[8];
static char got[96];
static unsigned made_links, freed, looked_up;
static const char *asker_path;
static int real_property, properties_mark, properties_second, asker_mark[8];
static void *properties_now = &properties_mark; // what the made links and the question belong to
static void question_make(void **link, void *map, const struct engine_string *path) {
    assert(map == properties_now && path->size == strlen(path->text) && made_links < 8);
    struct value_link *l = &value_links[made_links++];
    snprintf(l->key, sizeof l->key, "%s", path->text);
    l->says = (struct engine_string){strdup(path->text), path->size, ""};
    *link = l->head;
}
static void question_lead(void *link, const struct engine_string *path) {
    struct value_link *l = (struct value_link *)((char *)link - offsetof(struct value_link, head));
    assert(l == &value_links[made_links - 1] && path->size == strlen(path->text));
    snprintf(l->leads, sizeof l->leads, "%s", path->text);
}
static void question_get(void **property, void *map, const struct engine_string *path) {
    assert(map == (void *)(uintptr_t)asker_mark[0] && path->size == strlen(path->text));
    looked_up++;
    snprintf(got, sizeof got, "%s", path->text);
    *property = &real_property;
    for (unsigned i = 0; i < made_links; i++)
        if (!strcmp(value_links[i].key, path->text)) *property = value_links[i].head;
}
static void question_node(struct engine_string *path, const void *node) {
    assert(node == (const char *)asker_mark + 8);
    *path = (struct engine_string){asker_path, (uint32_t)strlen(asker_path), ""};
}
static void question_end(struct engine_string *text) { assert(text->text == asker_path); freed++; }

// Enters as Engine does: r7 all properties, r8 the asking unit, r9 and r2 the path, the answer at [fp, #-204]; back behind the call it replaces.
// (asker_mark[0] is where the properties are, for this entry alone.)
__attribute__((naked, noinline, target("arm"))) static void ask(void *site, const void *path, void *frame, const void *asker) {
    __asm__("push {r3, r4-r11, lr}\n mov r11, r2\n mov r2, r1\n mov r9, r1\n mov r8, r3\n ldr r7, [r3]\n bx r0\n"
            ".global mixer_question_back\n mixer_question_back:\n pop {r3, r4-r11, pc}\n");
}
extern char mixer_question_back[];

static void questions(uchar *image, size_t page) {
    static const size_t anchors[] = {0x17425b0, 0x16f2238, 0x1708690, 0x3b2744};
    const size_t site = 0x17425b4;
    assert(sizeof(void *) == 4 && offsetof(struct value_link, says) - offsetof(struct value_link, head) == 0x30);
    for (unsigned a = 0; a < 4; a++) {
        image[anchors[a] + 4] ^= 1;
        prepare_mixer_question((uintptr_t)image, page);
        assert(!mixer_question_jump[1]);
        image[anchors[a] + 4] ^= 1;
    }
    const uint32_t made_before = layer_colours_jump[1];
    layer_colours_jump[1] = 0;
    prepare_mixer_question((uintptr_t)image, page);
    assert(!mixer_question_jump[1]); // not without the first part: the layout is off, another Engine, or its functions are not the known ones
    layer_colours_jump[1] = made_before;
    prepare_mixer_question((uintptr_t)image, page);
    assert(mixer_question_jump[1] && property_get == (void *)(image + 0x16f2238) && node_path == (void *)(image + 0x1708690) && engine_string_end == (void *)(image + 0x3b2744));
    engine_link_make = question_make, engine_link_lead = question_lead, property_get = question_get, node_path = question_node, engine_string_end = question_end;
    const uint32_t back[] = {0xe51ff004, (uint32_t)(uintptr_t)mixer_question_back};
    memcpy(image + site, mixer_question_jump, 8);
    memcpy(image + site + 12, back, sizeof back);
    assert(!mprotect(image + site / page * page, page, PROT_READ | PROT_EXEC));
    __builtin___clear_cache((char *)image + site, (char *)image + site + 20);

    static const char mixer[] = "/RemoteState/{00000000-0000-0000-8000-00059504141c}", player[] = "/RemoteState/{8fba5ced-9381-4d5c-b334-5bf935b8e49e}";
    static const char *const values[] = {"Track/CurrentBPM", "DeckIsMaster", "PlayState", "Track/LoopEnableState"};
    static const char *const others[] = {"/Engine/Deck3/PlayState", "/Engine/Deck12/PlayState", "/Engine/Deck2/Track/SongName", "/Engine/Deck1/PlayStat", "/Engine/Deck2/PlayStatePath", "/Engine/DeckCount", "/Engine/Deck1", "/Engine/Deck", "/Client/Preferences/PlayerJogColorA",
                                         "/Engine/Master/MasterTempo", "/Engine/Sync/Network/MasterStatus"};
    const struct { signed char a, b; char first, second; } roles[] = {{0, 2, '1', '3'}, {1, 3, '2', '4'}, {0, 1, '1', '2'}, {2, 3, '3', '4'}, {0, -1, '1', '3'}, {1, -1, '2', '4'}};
    uint32_t frame[128];
    unsigned checks = 0;
    asker_mark[0] = (int)(uintptr_t)&properties_mark;
    for (unsigned r = 0; r < sizeof roles / sizeof *roles; r++) {
        four_deck_route[0] = roles[r].a, four_deck_route[1] = roles[r].b;
        // Before anybody can ask, once: a link for each value of a layer that is not Engine's own deck of that number.
        layer_links_of = NULL, memset(value_links, 0, sizeof value_links), made_links = 0;
        layer_links_make(&properties_mark);
        assert(made_links == 4 * (unsigned)((roles[r].first != '1') + (roles[r].second != '2')));
        const unsigned links = made_links;
        for (int from_mixer = 0; from_mixer < 2; from_mixer++)
            for (int layer = 0; layer < 2; layer++)
                for (unsigned v = 0; v < 4; v++) {
                    char name[96], want[96];
                    asker_path = from_mixer ? mixer : player;
                    snprintf(name, sizeof name, "/Engine/Deck%d/%s", layer + 1, values[v]);
                    const char deck = layer ? roles[r].second : roles[r].first;
                    snprintf(want, sizeof want, "/Engine/Deck%c/%s", deck, v ? values[v] : "CurrentBPM"); // not Track/CurrentBPM: a link of Engine's, made later
                    const struct engine_string path = {name, (uint32_t)strlen(name), ""};
                    got[0] = 0, freed = looked_up = 0;
                    ask(image + site, &path, &frame[127], asker_mark);
                    void *answer = (void *)(uintptr_t)frame[127 - 51];
                    if (from_mixer && deck != '1' + layer) { // a link that says the asked name and leads to the player's own layer
                        const struct value_link *l = (struct value_link *)((char *)answer - offsetof(struct value_link, head));
                        assert(answer != &real_property && l >= value_links && l < value_links + links && !strcmp(l->says.text, name) && !strcmp(l->leads, want));
                    } else assert(answer == &real_property && !strcmp(got, name)); // the other player gets the copy it asks for
                    assert(looked_up == 1 && made_links == links); // one look-up as in Engine, and nothing is made at a question
                    assert(freed == (deck != '1' + layer));
                    checks++;
                }
        asker_path = mixer;
        for (unsigned o = 0; o < sizeof others / sizeof *others; o++) {
            const struct engine_string path = {others[o], (uint32_t)strlen(others[o]), ""};
            got[0] = 0;
            ask(image + site, &path, &frame[127], asker_mark);
            assert((void *)(uintptr_t)frame[127 - 51] == &real_property && !strcmp(got, others[o]) && made_links == links);
            checks++;
        }
    }
    // The preferences made a second time (Engine does not do that today). With other properties: until our links are made there too, a question gets Engine's
    // own answer, not a name that nobody has; then the new links. Back in the first ones Engine's own answer again. With the same properties nothing is made twice.
    four_deck_route[0] = 1, four_deck_route[1] = 3; // player 2: both layers have links
    layer_links_of = NULL, memset(value_links, 0, sizeof value_links), made_links = 0;
    static const char name[] = "/Engine/Deck1/PlayState";
    const struct engine_string path = {name, sizeof name - 1, ""};
    void *const maps[] = {&properties_mark, &properties_second};
    layer_links_make(maps[0]);
    layer_links_make(maps[0]);
    assert(made_links == 8);
    for (int second = 0; second < 2; second++) {
        if (second) {
            made_links = 0, memset(value_links, 0, sizeof value_links), properties_now = maps[1];
            layer_links_make(maps[1]);
            assert(made_links == 8 && layer_links_of == maps[1]);
        }
        for (int m = 0; m < 2; m++) {
            asker_mark[0] = (int)(uintptr_t)maps[m];
            got[0] = 0;
            ask(image + site, &path, &frame[127], asker_mark);
            if (m == second) assert((void *)(uintptr_t)frame[127 - 51] != &real_property && !strcmp(got, "/engine/Deck1/PlayState"));
            else assert((void *)(uintptr_t)frame[127 - 51] == &real_property && !strcmp(got, name));
            checks++;
        }
    }
    asker_path = "/RemoteState/{0000"; // cut short: nobody we know
    ask(image + site, &path, &frame[127], asker_mark);
    assert((void *)(uintptr_t)frame[127 - 51] == &real_property && !strcmp(got, name));
    checks++;
    printf("a mixer's questions about the two layers (#583): %u of them; anchor guards PASS\n", checks);
}

// The third place: Engine sends the packed message to one listener (r0 its line, r3 the listener, r7 the packed bytes, the message 12 bytes behind them).
static int beats; // the data of the message for all
static struct engine_bytes sent;
static unsigned sends, packs, ends;
static struct beat_message packed_from;
static struct beat_deck packed_decks[2];
static void beat_fake_pack(struct engine_bytes *bytes, const struct beat_message *message) {
    packs++, packed_from = *message;
    memcpy(packed_decks, message->deck, sizeof packed_decks);
    *bytes = (struct engine_bytes){&packs, "two", 3};
}
static void beat_fake_out(void *line, const struct engine_bytes *bytes, int now) { assert(line == &sends && now == 1 && !ends); sends++, sent = *bytes; }
static void beat_fake_end(struct engine_bytes *bytes) { assert(bytes->data == &packs && sends == 1); ends++; }
__attribute__((naked, noinline, target("arm"))) static void tell(void *line, void *site, const void *bytes, const void *listener) {
    __asm__("push {r3, r4-r11, lr}\n mov r7, r2\n mov r2, #0\n bx r1\n.global mixer_beat_back\n mixer_beat_back:\n cmp r7, #0\n pop {r3, r4-r11, pc}\n");
}
extern char mixer_beat_back[];

static void beat(uchar *image, size_t page) {
    static const size_t anchors[] = {0xf53400, 0xf5323c, 0xf52d98, 0x18946b0, 0x3b4e94};
    const size_t site = 0xf53404;
    assert(offsetof(struct beat_message, decks) == 16 && offsetof(struct beat_message, deck) == 24 && sizeof(struct beat_deck) == 32 && sizeof(struct engine_bytes) == 12);
    for (unsigned a = 0; a < 5; a++) {
        image[anchors[a] + 8] ^= 1;
        prepare_mixer_beat((uintptr_t)image, page);
        assert(!mixer_beat_jump[1]);
        image[anchors[a] + 8] ^= 1;
    }
    const uint32_t made_before = layer_colours_jump[1];
    layer_colours_jump[1] = 0;
    prepare_mixer_beat((uintptr_t)image, page);
    assert(!mixer_beat_jump[1]);
    layer_colours_jump[1] = made_before;
    prepare_mixer_beat((uintptr_t)image, page);
    assert(mixer_beat_jump[1] && beat_pack == (void *)(image + 0xf52d98) && beat_out == (void *)(image + 0x18946b0) && engine_bytes_end == (void *)(image + 0x3b4e94));
    beat_pack = beat_fake_pack, beat_out = beat_fake_out, engine_bytes_end = beat_fake_end;
    const uint32_t back[] = {0xe51ff004, (uint32_t)(uintptr_t)mixer_beat_back};
    memcpy(image + site, mixer_beat_jump, 8);
    memcpy(image + site + 12, back, sizeof back);
    assert(!mprotect(image + site / page * page, page, PROT_READ | PROT_EXEC));
    __builtin___clear_cache((char *)image + site, (char *)image + site + 20);

    // Behind the bytes in Engine's frame, where alignment puts it 12 bytes on; here the same distance by hand.
    _Alignas(8) static char frame[4 + 12 + sizeof(struct beat_message)];
    struct engine_bytes *bytes = (void *)(frame + 4);
    struct beat_message *message = (void *)(frame + 16);
    struct beat_deck decks[4] = {{1, 10, 101, 1000}, {2, 20, 102, 2000}, {3, 30, 103, 3000}, {4, 40, 104, 4000}};
    char mixer_unit[36] = {0}, player_unit[36] = {0};
    memcpy(mixer_unit + 28, "\x80\0\0\x05\x95\x04\x14\x1c", 8);
    memcpy(player_unit + 20, "\xed\x5c\xba\x8f\x81\x93\x5c\x4d\xb3\x34\x5b\xf9\x35\xb8\xe4\x9e", 16);
    char almost_unit[36] = {0};
    almost_unit[27] = 1; // zeros but for the last byte that counts
    const struct { signed char a, b; int first, second; } roles[] = {{0, 2, 1, 3}, {1, 3, 2, 4}, {0, 1, 1, 2}, {2, 3, 3, 4}, {0, -1, 1, 3}, {1, -1, 2, 4}, {2, -1, 3, 1}, {3, -1, 4, 2}};
    unsigned checks = 0;
    for (unsigned r = 0; r < sizeof roles / sizeof *roles; r++) {
        four_deck_route[0] = roles[r].a, four_deck_route[1] = roles[r].b;
        for (int count = 2; count <= 4; count += 2)
            for (int who = 0; who < 4; who++) { // a mixer, a player, another one, and a listener whose unit is gone
                const char *unit = who == 0 ? mixer_unit : who == 1 ? player_unit : who == 2 ? almost_unit : NULL;
                uint32_t listener[8] = {0, 0, (uint32_t)(uintptr_t)unit};
                *bytes = (struct engine_bytes){&beats, "all", 3};
                *message = (struct beat_message){2, 123456789012345ll, count, 1, decks, decks + count, decks + 4};
                sends = packs = ends = 0;
                tell(&sends, image + site, bytes, listener);
                assert(sends == 1);
                if (who == 0 && count == 4) {
                    assert(packs == 1 && ends == 1 && !strcmp(sent.text, "two"));
                    assert(packed_from.kind == 2 && packed_from.at == 123456789012345ll && packed_from.decks == 2 && packed_from.mark == 1 && packed_from.end - packed_from.deck == 2);
                    assert(!memcmp(&packed_decks[0], &decks[roles[r].first - 1], sizeof *decks) && !memcmp(&packed_decks[1], &decks[roles[r].second - 1], sizeof *decks));
                } else assert(!packs && !ends && sent.data == &beats && !strcmp(sent.text, "all")); // the message itself, not a copy
                assert(message->decks == count && message->deck == decks);
                checks++;
            }
    }
    printf("BeatInfo for a mixer (#583): %u messages; anchor guards PASS\n", checks);
}

int main(int argc, char **argv) {
    assert(argc == 2);
    const size_t page = (size_t)sysconf(_SC_PAGESIZE), site = 0x1c9e8b0, size = (site / page + 1) * page;
    uchar *image = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(image != MAP_FAILED);
    int fd = open(argv[1], O_RDONLY);
    static const size_t anchors[] = {0x1c9e8b0, 0x16f4554, 0x16f36f0, 0x17425b0, 0x16f2238, 0x1708690, 0x3b2744, 0xf53400, 0xf5323c, 0xf52d98, 0x18946b0, 0x3b4e94};
    for (unsigned i = 0; i < sizeof anchors / sizeof *anchors; i++) assert(fd >= 0 && pread(fd, image + anchors[i], 20, (off_t)anchors[i]) == 20);
    close(fd);
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++)
        if (!strcmp(engine_builds[i].name, "5.4.0")) build = &engine_builds[i];
    assert(build);
    const struct engine_build *stock = build;
    const struct engine_edit *edit = NULL;
    for (unsigned i = 0; i < build->edit_count; i++)
        if (build->edits[i].offset == site) edit = &build->edits[i];
    assert(edit && edit->size == 8 && edit->feature == HF_FOUR_DECK && edit->replacement == (const char *)layer_colours_jump);
    assert(!memcmp(image + site, edit->expected, 8));

    // Without the layout, on the consoles (four_deck_pad_on is a player's) and for another Engine the site stays the official one.
    prepare_layer_colours((uintptr_t)image, page);
    assert(!layer_colours_jump[1]);
    four_deck_pad_on = 1;
    build = &engine_builds[1];
    assert(build != stock);
    prepare_layer_colours((uintptr_t)image, page);
    assert(!layer_colours_jump[1]);
    build = stock;
    for (unsigned a = 0; a < 3; a++)
        for (unsigned i = 0; i < 12; i += 4) {
            image[anchors[a] + i] ^= 1;
            prepare_layer_colours((uintptr_t)image, page);
            assert(!layer_colours_jump[1]);
            image[anchors[a] + i] ^= 1;
        }
    prepare_layer_colours((uintptr_t)image, page);
    assert(layer_colours_jump[1] && engine_link_make == (void *)(image + anchors[1]) && engine_link_lead == (void *)(image + anchors[2]));
    engine_link_make = fake_make;
    engine_link_lead = fake_lead;
    const uint32_t back[] = {0xe51ff004, (uint32_t)(uintptr_t)layer_colours_back};
    memcpy(image + site, layer_colours_jump, 8);
    memcpy(image + site + 8, back, sizeof back);
    assert(!mprotect(image + site / page * page, page, PROT_READ | PROT_EXEC));
    __builtin___clear_cache((char *)image + site, (char *)image + site + 16);

    unsigned checks = 0;
    const struct { signed char a, b; int first, second; } roles[] = {{0, 2, 1, 3}, {1, 3, 2, 4}, {0, 1, 1, 2}, {2, 3, 3, 4}, {0, -1, 1, 3}, {1, -1, 2, 4}, {2, -1, 3, 1}, {3, -1, 4, 2}};
    for (unsigned r = 0; r < sizeof roles / sizeof *roles; r++)
        for (int console = 0; console < 2; console++) {
            uint32_t object[64] = {0}, frame[128] = {0}, out[10] = {0};
            uchar config[0x240] = {0};
            int map;
            char colour[32];
            config[0x23e] = (uchar)console;
            object[3] = (uint32_t)(uintptr_t)&map;
            frame[127 - 66] = (uint32_t)(uintptr_t)config; // [fp, #-264]
            made = led = 0;
            four_deck_route[0] = roles[r].a, four_deck_route[1] = roles[r].b;
            enter(image + site, object, &frame[127], out);
            assert(made == 2 && led == 2);
            assert(seen[0].link == (void **)&object[41] && seen[1].link == (void **)&object[42] && seen[0].map == &map && seen[1].map == &map);
            assert(object[41] == (uint32_t)(uintptr_t)&link_object[0] && object[42] == (uint32_t)(uintptr_t)&link_object[1]);
            assert(!strcmp(seen[0].name, "/Client/Preferences/PlayerJogColorA") && !strcmp(seen[1].name, "/Client/Preferences/PlayerJogColorB"));
            snprintf(colour, sizeof colour, "/Engine/Deck%d/Color", roles[r].first);
            assert(!strcmp(seen[0].colour, colour));
            snprintf(colour, sizeof colour, "/Engine/Deck%d/Color", roles[r].second);
            assert(!strcmp(seen[1].colour, colour));
            // what the two displaced loads leave behind, r3 = 0 as before, and nothing else touched
            const uint32_t want[] = {(uint32_t)console, 0, 44, (uint32_t)(uintptr_t)object, 66, 77, 88, 99, 110, (uint32_t)(uintptr_t)&frame[127]};
            assert(!memcmp(out, want, sizeof want));
            checks++;
            // made once: a second visit leaves them
            made = led = 0;
            enter(image + site, object, &frame[127], out);
            assert(!made && !led);
        }
    printf("layer colours for a mixer (#583): %u roles and entries; layout, build and anchor guards PASS\n", checks);
    questions(image, page);
    beat(image, page);
    return 0;
}
